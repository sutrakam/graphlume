package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/search"
)

// codeTokenizerSlice is how many files_fts rows the rebuild reads at a time,
// so the upgrade of a large index holds one slice of text in memory.
const codeTokenizerSlice = 500

// rebuildFilesFTSAsCode is the data step of 0025_code_tokenizer: files_fts is
// recreated with tokenize = 'unicode61' (no stemming) in the layout it had,
// inline or contentless, and every row is written again with its expanded
// column recomputed by search.ExpandIdentifiers.
//
// An inline table is read from its own columns. A contentless one stores no
// text, so each row's text comes from file_text and its path from files,
// through files_fts_map; a row with neither indexes nothing a reader can
// return and is not carried over.
func rebuildFilesFTSAsCode(ctx context.Context, tx *sql.Tx) error {
	var inline int
	if err := tx.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE name = 'files_fts_content'`).Scan(&inline); err != nil {
		return fmt.Errorf("read the files_fts layout: %w", err)
	}
	create := `CREATE VIRTUAL TABLE files_fts_new USING fts5(
	    path, content, expanded,
	    tokenize = 'unicode61')`
	read := `SELECT rowid, path, content, NULL, NULL FROM files_fts
	          WHERE rowid > ? ORDER BY rowid LIMIT ?`
	if inline == 0 {
		create = `CREATE VIRTUAL TABLE files_fts_new USING fts5(
	    path, content, expanded,
	    tokenize = 'unicode61',
	    content = '', contentless_delete = 1)`
		read = `SELECT m.fts_rowid, f.path, NULL, ft.codec, ft.z
		          FROM files_fts_map m
		          JOIN files f      ON f.id = m.file_id
		          JOIN file_text ft ON ft.file_id = m.file_id
		         WHERE m.fts_rowid > ? ORDER BY m.fts_rowid LIMIT ?`
	}
	if _, err := tx.ExecContext(ctx, create); err != nil {
		return fmt.Errorf("create files_fts: %w", err)
	}
	insert, err := tx.PrepareContext(ctx,
		`INSERT INTO files_fts_new (rowid, path, content, expanded) VALUES (?,?,?,?)`)
	if err != nil {
		return fmt.Errorf("prepare files_fts: %w", err)
	}
	defer func() { _ = insert.Close() }()

	type row struct {
		rowid         int64
		path, content string
	}
	var last int64
	for {
		rows, err := tx.QueryContext(ctx, read, last, codeTokenizerSlice)
		if err != nil {
			return fmt.Errorf("read files_fts: %w", err)
		}
		var slice []row
		for rows.Next() {
			var (
				r       row
				path    sql.NullString
				content sql.NullString
				codec   sql.NullInt64
				z       []byte
			)
			if err := rows.Scan(&r.rowid, &path, &content, &codec, &z); err != nil {
				_ = rows.Close()
				return fmt.Errorf("scan files_fts: %w", err)
			}
			r.path, r.content = path.String, content.String
			if codec.Valid {
				if r.content, err = DecodeFileText(int(codec.Int64), z); err != nil {
					_ = rows.Close()
					return fmt.Errorf("decode the text of %q: %w", r.path, err)
				}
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
			if _, err := insert.ExecContext(ctx, r.rowid, r.path, r.content, search.ExpandIdentifiers(r.content)); err != nil {
				return fmt.Errorf("index %q: %w", r.path, err)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE files_fts`); err != nil {
		return fmt.Errorf("drop files_fts: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE files_fts_new RENAME TO files_fts`); err != nil {
		return fmt.Errorf("rename files_fts: %w", err)
	}
	return nil
}
