package registry

import (
	"context"
	"database/sql"
	"fmt"

	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sutrakam/graphlume/internal/search"
	"github.com/sutrakam/graphlume/internal/store"
)

// File text: files_fts is contentless (migration 0032): it indexes each
// file's redacted text without keeping it, and file_blobs holds the text once,
// zstd-compressed, with its length and SHA-256.
//
// Every reader selects gl_file_blob(fb.zstd, fb.raw_len) with
// JOIN file_blobs fb ON fb.file_id = m.file_id (m is the files_fts_map alias
// of the query).

// ftsMatchedFiles selects the ids of the files whose text matches the
// full-text query bound to its one parameter. A file stored as several rows
// (FTSChunkBytes) is one id, not one per matching row, so a reader written as
// f.id IN (`+ftsMatchedFiles+`) reads each file's text once.
const ftsMatchedFiles = `SELECT m.file_id FROM files_fts
		  JOIN files_fts_map m ON m.fts_rowid = files_fts.rowid
		 WHERE files_fts MATCH ?`

// fileHasFTS is the condition that the file aliased f has text in files_fts,
// true once however many rows hold it.
const fileHasFTS = `EXISTS (SELECT 1 FROM files_fts_map m
		  JOIN files_fts ON files_fts.rowid = m.fts_rowid WHERE m.file_id = f.id)`

// fileBlobSQL writes a file's text; the writer, an in-place update and the
// stored-text rewrite all use it.
const fileBlobSQL = `INSERT OR REPLACE INTO file_blobs (file_id, zstd, raw_len, sha256) VALUES (?,?,?,?)`

// storeFileBlob writes a file's text to file_blobs through st (a statement
// prepared from fileBlobSQL), inside the transaction that wrote its files_fts
// row.
func storeFileBlob(ctx context.Context, st *sql.Stmt, fileID int64, content string) error {
	z, n, sum := store.EncodeFileBlob(content)
	if _, err := st.ExecContext(ctx, fileID, z, n, sum); err != nil {
		return fmt.Errorf("store text: %w", err)
	}
	return nil
}

// searchableText is s with every NUL byte made a space and every byte that is
// not part of valid UTF-8 made '?'. The walker decides a file is text from its
// head, so either can sit further in, and neither belongs in the search index
// or in a snippet. One byte stays one byte: offsets the parsers recorded into
// the file still point at the same text.
func searchableText(s string) string {
	if utf8.ValidString(s) && strings.IndexByte(s, 0) < 0 {
		return s
	}
	b := []byte(s)
	for i := 0; i < len(b); {
		if b[i] == 0 {
			b[i] = ' '
			i++
			continue
		}
		r, n := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && n == 1 {
			b[i] = '?'
		}
		i += n
	}
	return string(b)
}

// FTSChunkBytes is the most text one files_fts row holds. FTS5 builds a row's
// terms in memory before it can write any of them, at roughly 60 bytes per
// byte of text when the text is mostly distinct words (a generated table, a
// data file), and that memory is SQLite's, outside the Go heap and so outside
// --memory-limit: one 16 MB file of distinct identifiers took a 1 GB peak
// (CLI end-to-end IN-D3). A longer text is written as several rows, each
// mapped to the file in files_fts_map, which bounds the peak per row.
//
// Every file of at most this size keeps one row, as before. The engine matches
// a query one row at a time; for a longer file, a search whose words must all
// match, or one of which must not (AND, NOT), is evaluated on the whole file
// (matchChunked, chunkedFilesHolding). What still has to fall in one piece is
// what is about distance: the words of one quoted phrase, and NEAR, which no
// search a caller types can contain (mcp.FTSQuery quotes it as a word) and no
// reader uses. Such a match is missed only where it straddles a cut, which
// ftsChunks puts at a line end where there is one.
const FTSChunkBytes = 1 << 20

// ftsChunks splits text into the pieces files_fts stores, each at most
// FTSChunkBytes: after a newline where there is one, else after a byte that
// cannot be part of a word, else at a rune boundary. A word is never split
// where a line or a separator allows.
func ftsChunks(text string) []string {
	if len(text) <= FTSChunkBytes {
		return []string{text}
	}
	var out []string
	for len(text) > FTSChunkBytes {
		head := text[:FTSChunkBytes]
		cut := strings.LastIndexByte(head, '\n') + 1
		if cut == 0 {
			cut = strings.LastIndexFunc(head, func(r rune) bool {
				return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
			})
			if cut >= 0 {
				_, n := utf8.DecodeRuneInString(head[cut:])
				cut += n
			}
		}
		if cut <= 0 {
			cut = FTSChunkBytes
			for cut > 0 && !utf8.RuneStart(text[cut]) {
				cut--
			}
			if cut == 0 {
				cut = FTSChunkBytes
			}
		}
		out = append(out, text[:cut])
		text = text[cut:]
	}
	return append(out, text)
}

// writeFileFTS writes text's files_fts rows, one per ftsChunks piece, and maps
// each to the file. expanded is search.ExpandIdentifiers(text), or "" for the
// function to compute it; a text of several pieces has each piece expanded on
// its own.
func writeFileFTS(path, text, expanded string,
	insert func(path, content, expanded string) (sql.Result, error), mapRow func(rowid int64) error) error {
	chunks := ftsChunks(text)
	for _, c := range chunks {
		e := expanded
		if len(chunks) > 1 || e == "" {
			e = search.ExpandIdentifiers(c)
		}
		res, err := insert(path, c, e)
		if err != nil {
			return err
		}
		rowid, err := res.LastInsertId()
		if err != nil {
			return fmt.Errorf("read rowid: %w", err)
		}
		if err := mapRow(rowid); err != nil {
			return fmt.Errorf("map fts row: %w", err)
		}
	}
	return nil
}
