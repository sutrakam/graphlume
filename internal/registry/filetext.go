package registry

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"strings"
	"unicode/utf8"
)

// File text: files_fts is contentless (migration 0032): it indexes each
// file's redacted text without keeping it, and file_blobs holds the text once,
// zstd-compressed, with its length and SHA-256.
//
// Every reader selects gl_file_blob(fb.zstd, fb.raw_len) with
// JOIN file_blobs fb ON fb.file_id = m.file_id (m is the files_fts_map alias
// of the query).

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
