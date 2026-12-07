package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/search"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// StoredFileText is the searchable text one file should hold in place of what
// an index stores for it now: Text replaces the file's text, in files_fts or
// file_text, whichever layout the index has.
type StoredFileText struct {
	FileID   int64
	FTSRowID int64
	Path     string
	Text     string
}

// StoredFileTextChanges reads every file's stored text, in either layout, and
// returns the files whose text rewrite(path, text) changes, with the new text.
// path is files.path; text is what every reader serves (gl_file_text). On the
// inline layout a row also changes when its own path, content or expanded
// column is not what the index writer would have stored for the new text, so
// a row whose index disagrees with the text it serves is rewritten too. A
// contentless files_fts cannot be read back; only its served text is judged.
//
// It only reads, so it may run on a read-only database.
func (r *Registry) StoredFileTextChanges(ctx context.Context, rewrite func(path, text string) string) ([]StoredFileText, error) {
	contentless, err := contentlessFileText(ctx, r.db)
	if err != nil {
		return nil, fmt.Errorf("registry: stored file text: %w", err)
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT m.file_id, m.fts_rowid, f.path, gl_file_text(x.content, ft.codec, ft.z),
		       x.path, x.content, x.expanded
		  FROM files_fts_map m
		  JOIN files f     ON f.id = m.file_id
		  JOIN files_fts x ON x.rowid = m.fts_rowid
		  LEFT JOIN file_text ft ON ft.file_id = m.file_id
		 ORDER BY m.fts_rowid`)
	if err != nil {
		return nil, fmt.Errorf("registry: stored file text: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []StoredFileText
	for rows.Next() {
		var c StoredFileText
		var served, xPath, xContent, xExpanded sql.NullString
		if err := rows.Scan(&c.FileID, &c.FTSRowID, &c.Path, &served, &xPath, &xContent, &xExpanded); err != nil {
			return nil, fmt.Errorf("registry: stored file text: %w", err)
		}
		c.Text = rewrite(c.Path, served.String)
		changed := c.Text != served.String
		if !changed && !contentless {
			changed = xPath.String != c.Path || xContent.String != c.Text ||
				xExpanded.String != search.ExpandIdentifiers(c.Text)
		}
		if changed {
			out = append(out, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("registry: stored file text: %w", err)
	}
	return out, nil
}

// RewriteStoredFileText stores each file's new text in one transaction, as the
// index writer stores it: the files_fts row is deleted and inserted again
// under the same rowid with the text and its expanded identifiers (a
// contentless row can only be replaced, not updated), file_text holds the
// text when files_fts is contentless (and is kept in step on the inline layout
// if a row exists), and when the index has definition rows, those of the
// file's functions and methods are rebuilt from the new text.
func (r *Registry) RewriteStoredFileText(ctx context.Context, changes []StoredFileText) error {
	if len(changes) == 0 {
		return nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: rewrite file text: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	contentless, err := contentlessFileText(ctx, tx)
	if err != nil {
		return fmt.Errorf("registry: rewrite file text: %w", err)
	}
	var one int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM defs_fts LIMIT 1`).Scan(&one); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("registry: rewrite file text: definition index: %w", err)
	}
	hasDefs := one == 1

	textSQL := `UPDATE file_text SET codec = ?2, z = ?3 WHERE file_id = ?1`
	if contentless {
		textSQL = `INSERT OR REPLACE INTO file_text (file_id, codec, z) VALUES (?1, ?2, ?3)`
	}
	var del, ins, text, defDel, defIns *sql.Stmt
	for _, p := range []struct {
		dst  **sql.Stmt
		text string
	}{
		{&del, `DELETE FROM files_fts WHERE rowid = ?`},
		{&ins, `INSERT INTO files_fts (rowid, path, content, expanded) VALUES (?,?,?,?)`},
		{&text, textSQL},
		{&defDel, `DELETE FROM defs_fts WHERE rowid IN (SELECT id FROM symbols WHERE file_id = ?)`},
		{&defIns, insertDefSQL},
	} {
		st, err := tx.PrepareContext(ctx, p.text)
		if err != nil {
			return fmt.Errorf("registry: rewrite file text: prepare: %w", err)
		}
		defer func() { _ = st.Close() }()
		*p.dst = st
	}

	for _, c := range changes {
		c.Text = searchableText(c.Text)
		if _, err := del.ExecContext(ctx, c.FTSRowID); err != nil {
			return fmt.Errorf("registry: rewrite file text of %q: %w", c.Path, err)
		}
		if _, err := ins.ExecContext(ctx, c.FTSRowID, c.Path, c.Text, search.ExpandIdentifiers(c.Text)); err != nil {
			return fmt.Errorf("registry: rewrite file text of %q: %w", c.Path, err)
		}
		codec, z, err := encodeFileText(c.Text)
		if err != nil {
			return fmt.Errorf("registry: rewrite file text of %q: %w", c.Path, err)
		}
		if _, err := text.ExecContext(ctx, c.FileID, codec, z); err != nil {
			return fmt.Errorf("registry: rewrite file text of %q: store: %w", c.Path, err)
		}
		if !hasDefs {
			// An index without definition rows is backfilled from the
			// stored text, which is now the new text.
			continue
		}
		if _, err := defDel.ExecContext(ctx, c.FileID); err != nil {
			return fmt.Errorf("registry: rewrite definition text of %q: %w", c.Path, err)
		}
		spans, err := fileDefinitionSpans(ctx, tx, c.FileID)
		if err != nil {
			return fmt.Errorf("registry: rewrite definition text of %q: %w", c.Path, err)
		}
		if err := insertDefinitionTexts(ctx, defIns, c.Text, spans); err != nil {
			return fmt.Errorf("registry: rewrite definition text of %q: %w", c.Path, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("registry: rewrite file text: commit: %w", err)
	}
	return nil
}

// fileDefinitionSpans returns the spans of one file's functions and methods,
// as BackfillDefinitionText reads them.
func fileDefinitionSpans(ctx context.Context, tx *sql.Tx, fileID int64) ([]DefinitionSpan, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, name, start_line, end_line, start_col, end_col
		  FROM symbols
		 WHERE file_id = ? AND kind IN (?, ?)
		 ORDER BY id`, fileID, string(model.KindFunction), string(model.KindMethod))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []DefinitionSpan
	for rows.Next() {
		var sp DefinitionSpan
		if err := rows.Scan(&sp.ID, &sp.Name, &sp.Start, &sp.End, &sp.StartCol, &sp.EndCol); err != nil {
			return nil, err
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}
