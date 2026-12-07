package registry

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"strings"
	"unicode/utf8"
)

// File text, in one of two layouts of one index:
//
//   - inline (default): files_fts is a plain FTS5 table, which stores each
//     file's redacted text next to its index.
//   - compressed (storage.file_text: compressed): files_fts is contentless
//     (index only, contentless_delete) and file_text holds the text once,
//     flate-compressed.
//
// Every reader selects gl_file_text(files_fts.content, ft.codec, ft.z) with
// LEFT JOIN file_text ft ON ft.file_id = m.file_id (m is the files_fts_map
// alias of the query), which serves both.

func encodeFileText(s string) (int, []byte, error)   { return store.EncodeFileText(s) }
func decodeFileText(c int, z []byte) (string, error) { return store.DecodeFileText(c, z) }

// contentlessFileText reports whether files_fts holds no text of its own.
func contentlessFileText(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (bool, error) {
	var content, table int
	if err := q.QueryRowContext(ctx, `
		SELECT (SELECT count(*) FROM sqlite_master WHERE name = 'files_fts_content'),
		       (SELECT count(*) FROM sqlite_master WHERE name = 'file_text')`).Scan(&content, &table); err != nil {
		return false, err
	}
	return content == 0 && table == 1, nil
}

// storeFileText writes a file's text to file_text when files_fts is
// contentless, inside the transaction that wrote the files_fts row.
func storeFileText(ctx context.Context, tx *sql.Tx, st *writerStmts, fileID int64, content string) error {
	compress, err := contentlessFileText(ctx, tx)
	if err != nil || !compress {
		return err
	}
	codec, z, err := encodeFileText(content)
	if err != nil {
		return err
	}
	if _, err := st.fileText.ExecContext(ctx, fileID, codec, z); err != nil {
		return fmt.Errorf("store text: %w", err)
	}
	return nil
}

// CompressFileText rebuilds files_fts contentless and moves every file's text
// into file_text, compressed, in one transaction. It does nothing on an index
// that is already contentless, so it is safe to call before every index. It
// returns how many files' text it moved.
//
// One transaction, deliberately: the old and new tables must swap atomically,
// and it runs once per index. It takes the write lock for as long as the
// text takes to compress.
func (r *Registry) CompressFileText(ctx context.Context) (int, error) {
	done, err := contentlessFileText(ctx, r.db)
	if err != nil {
		return 0, fmt.Errorf("registry: compress file text: %w", err)
	}
	if done {
		return 0, nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: compress file text: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// Re-check under the write lock: another process may have converted it.
	if done, err := contentlessFileText(ctx, tx); err != nil || done {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `
		CREATE VIRTUAL TABLE files_fts_new USING fts5(
		    path, content, expanded,
		    tokenize = 'porter unicode61',
		    content = '', contentless_delete = 1)`); err != nil {
		return 0, fmt.Errorf("registry: compress file text: create: %w", err)
	}
	type row struct {
		rowid                   int64
		path, content, expanded string
		fileID                  sql.NullInt64
	}
	moved := 0
	var last int64
	for {
		rows, err := tx.QueryContext(ctx, `
			SELECT x.rowid, x.path, x.content, x.expanded, m.file_id
			  FROM files_fts x LEFT JOIN files_fts_map m ON m.fts_rowid = x.rowid
			 WHERE x.rowid > ? ORDER BY x.rowid LIMIT 500`, last)
		if err != nil {
			return 0, fmt.Errorf("registry: compress file text: read: %w", err)
		}
		var batch []row
		for rows.Next() {
			var b row
			if err := rows.Scan(&b.rowid, &b.path, &b.content, &b.expanded, &b.fileID); err != nil {
				_ = rows.Close()
				return 0, fmt.Errorf("registry: compress file text: scan: %w", err)
			}
			batch = append(batch, b)
		}
		if err := rows.Close(); err != nil {
			return 0, err
		}
		if len(batch) == 0 {
			break
		}
		for _, b := range batch {
			last = b.rowid
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO files_fts_new (rowid, path, content, expanded) VALUES (?,?,?,?)`,
				b.rowid, b.path, b.content, b.expanded); err != nil {
				return 0, fmt.Errorf("registry: compress file text: index %q: %w", b.path, err)
			}
			if !b.fileID.Valid {
				continue
			}
			codec, z, err := encodeFileText(b.content)
			if err != nil {
				return 0, err
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT OR REPLACE INTO file_text (file_id, codec, z) VALUES (?,?,?)`, b.fileID.Int64, codec, z); err != nil {
				return 0, fmt.Errorf("registry: compress file text: store %q: %w", b.path, err)
			}
			moved++
		}
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE files_fts`); err != nil {
		return 0, fmt.Errorf("registry: compress file text: drop: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE files_fts_new RENAME TO files_fts`); err != nil {
		return 0, fmt.Errorf("registry: compress file text: rename: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("registry: compress file text: commit: %w", err)
	}
	return moved, nil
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
