package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"fmt"

	"github.com/klauspost/compress/zstd"
	"github.com/sutrakam/graphlume/internal/search"
	"modernc.org/sqlite"
)

// A file's searchable text is stored once, in file_blobs (migration 0032):
// zstd-compressed, with its length and SHA-256. files_fts is contentless and
// indexes the text without keeping it.

// MaxFileBlobBytes is the most text one file_blobs row may hold: the largest
// file the indexer can be configured to read (config.HardMaxFileBytes). An
// index may have been pulled from elsewhere, so a row's raw_len and frame are
// not trusted to stay under it: a read past it is an error.
const MaxFileBlobBytes int64 = 8 << 20

// One encoder and one decoder serve every caller: EncodeAll and DecodeAll are
// safe for concurrent use.
var (
	blobEncoder    = newBlobEncoder()
	blobDecoder, _ = zstd.NewReader(nil, zstd.WithDecoderConcurrency(0),
		zstd.WithDecoderMaxMemory(uint64(MaxFileBlobBytes)))
)

// newBlobEncoder builds the encoder EncodeFileBlob uses, with one inner
// encoder rather than one per CPU.
//
// EncodeAll takes inner encoders from a queue in turn, and each keeps a
// 16 MiB history buffer from the first text longer than one block (128 KiB)
// it is given, for as long as the encoder lives. With the library's default
// of one per CPU, a single goroutine writing files one after another walked
// the whole queue: 160 MiB stayed resident for the rest of an index run on a
// ten-core machine, and counted as live heap it raised what the collector let
// the run grow to. Blobs are encoded by the goroutine that writes them to the
// index, and the index has one writer, so one inner encoder serves it without
// waiting; another caller at the same moment waits its turn. The frames are
// byte for byte what they were.
func newBlobEncoder() *zstd.Encoder {
	enc, _ := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault), blobEncoderConcurrency)
	return enc
}

// blobEncoderConcurrency is the one inner encoder newBlobEncoder asks for.
var blobEncoderConcurrency = zstd.WithEncoderConcurrency(1)

// EncodeFileBlob is what file_blobs stores for text: its zstd frame, its
// length in bytes (raw_len) and its SHA-256.
func EncodeFileBlob(text string) (z []byte, rawLen int, sum []byte) {
	h := sha256.Sum256([]byte(text))
	return blobEncoder.EncodeAll([]byte(text), nil), len(text), h[:]
}

// DecodeFileBlob is EncodeFileBlob's inverse. A frame that does not decode to
// rawLen bytes is an error, not a short text, and so is a rawLen or a frame
// past MaxFileBlobBytes.
func DecodeFileBlob(z []byte, rawLen int64) (string, error) {
	if rawLen < 0 || rawLen > MaxFileBlobBytes {
		return "", fmt.Errorf("file blob: raw_len %d is outside 0..%d", rawLen, MaxFileBlobBytes)
	}
	out, err := blobDecoder.DecodeAll(z, make([]byte, 0, rawLen))
	if err != nil {
		return "", fmt.Errorf("file blob: %w", err)
	}
	if int64(len(out)) != rawLen {
		return "", fmt.Errorf("file blob: %d bytes, raw_len says %d", len(out), rawLen)
	}
	return string(out), nil
}

// FileBlobFunc is the SQL function that reads a file's text:
// gl_file_blob(fb.zstd, fb.raw_len), with file_blobs fb joined on the file's
// id. Every reader of stored file text selects it.
const FileBlobFunc = "gl_file_blob"

func init() {
	sqlite.MustRegisterDeterministicScalarFunction(FileBlobFunc, 2,
		func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			if args[0] == nil {
				return nil, nil
			}
			z, ok := args[0].([]byte)
			if !ok {
				return nil, fmt.Errorf("file blob: unexpected %T", args[0])
			}
			n, _ := args[1].(int64)
			return DecodeFileBlob(z, n)
		})
}

// fileBlobsSlice is how many files the 0032 rebuild reads at a time, so the
// upgrade of a large index holds one slice of text in memory.
const fileBlobsSlice = 500

// moveTextToFileBlobs is the data step of 0032_file_blobs. files_fts is
// recreated contentless with the same rowids, and each file's text moves to
// file_blobs: read from files_fts's own content column on the inline layout,
// or from file_text on the compressed one (whose table is then dropped). The
// path and expanded columns are carried over as they were; a row without a
// map row indexes nothing a reader can return and is not carried over.
func moveTextToFileBlobs(ctx context.Context, tx *sql.Tx) error {
	var inline, legacy int
	if err := tx.QueryRowContext(ctx, `
		SELECT (SELECT count(*) FROM sqlite_master WHERE name = 'files_fts_content'),
		       (SELECT count(*) FROM sqlite_master WHERE name = 'file_text')`).Scan(&inline, &legacy); err != nil {
		return fmt.Errorf("read the files_fts layout: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `CREATE VIRTUAL TABLE files_fts_new USING fts5(
	    path, content, expanded,
	    tokenize = 'unicode61',
	    content = '', contentless_delete = 1)`); err != nil {
		return fmt.Errorf("create files_fts: %w", err)
	}
	// The inline layout reads its text and columns from files_fts. A
	// contentless one cannot be read back: its text comes from file_text and
	// its expanded column is recomputed, as 0027 did.
	read := `SELECT m.fts_rowid, m.file_id, x.path, x.content, NULL, NULL, x.expanded
	           FROM files_fts_map m JOIN files_fts x ON x.rowid = m.fts_rowid
	          WHERE m.fts_rowid > ? ORDER BY m.fts_rowid LIMIT ?`
	if inline == 0 {
		if legacy == 0 {
			return fmt.Errorf("files_fts keeps no text and there is no file_text to read it from")
		}
		read = `SELECT m.fts_rowid, m.file_id, f.path, NULL, ft.codec, ft.z, NULL
		          FROM files_fts_map m
		          JOIN files f      ON f.id = m.file_id
		          JOIN file_text ft ON ft.file_id = m.file_id
		         WHERE m.fts_rowid > ? ORDER BY m.fts_rowid LIMIT ?`
	}
	insert, err := tx.PrepareContext(ctx,
		`INSERT INTO files_fts_new (rowid, path, content, expanded) VALUES (?,?,?,?)`)
	if err != nil {
		return fmt.Errorf("prepare files_fts: %w", err)
	}
	defer func() { _ = insert.Close() }()
	blob, err := tx.PrepareContext(ctx,
		`INSERT OR REPLACE INTO file_blobs (file_id, zstd, raw_len, sha256) VALUES (?,?,?,?)`)
	if err != nil {
		return fmt.Errorf("prepare file_blobs: %w", err)
	}
	defer func() { _ = blob.Close() }()

	type row struct {
		rowid, fileID           int64
		path, content, expanded string
		recompute               bool
	}
	var last int64
	for {
		rows, err := tx.QueryContext(ctx, read, last, fileBlobsSlice)
		if err != nil {
			return fmt.Errorf("read files_fts: %w", err)
		}
		var slice []row
		for rows.Next() {
			var (
				r                       row
				path, content, expanded sql.NullString
				codec                   sql.NullInt64
				z                       []byte
			)
			if err := rows.Scan(&r.rowid, &r.fileID, &path, &content, &codec, &z, &expanded); err != nil {
				_ = rows.Close()
				return fmt.Errorf("scan files_fts: %w", err)
			}
			r.path, r.content, r.expanded = path.String, content.String, expanded.String
			if codec.Valid {
				if r.content, err = DecodeFileText(int(codec.Int64), z); err != nil {
					_ = rows.Close()
					return fmt.Errorf("decode the text of %q: %w", r.path, err)
				}
				r.recompute = true
			}
			slice = append(slice, r)
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("read files_fts: %w", err)
		}
		if len(slice) == 0 {
			break
		}
		for _, r := range slice {
			last = r.rowid
			if r.recompute {
				r.expanded = search.ExpandIdentifiers(r.content)
			}
			if _, err := insert.ExecContext(ctx, r.rowid, r.path, r.content, r.expanded); err != nil {
				return fmt.Errorf("index %q: %w", r.path, err)
			}
			z, n, sum := EncodeFileBlob(r.content)
			if _, err := blob.ExecContext(ctx, r.fileID, z, n, sum); err != nil {
				return fmt.Errorf("store the text of %q: %w", r.path, err)
			}
		}
	}
	for _, q := range []string{
		`DROP TABLE files_fts`,
		`ALTER TABLE files_fts_new RENAME TO files_fts`,
		`DROP TABLE IF EXISTS file_text`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("%s: %w", q, err)
		}
	}
	return nil
}
