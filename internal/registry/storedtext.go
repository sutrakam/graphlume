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
	return storedFileTextChanges(ctx, r.db, rewrite)
}

// querier is what reading stored text needs: a database or a transaction.
type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func storedFileTextChanges(ctx context.Context, q querier, rewrite func(path, text string) string) ([]StoredFileText, error) {
	contentless, err := contentlessFileText(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("registry: stored file text: %w", err)
	}
	rows, err := q.QueryContext(ctx, `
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
	if err := rewriteStoredFileTextTx(ctx, tx, changes); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("registry: rewrite file text: commit: %w", err)
	}
	return nil
}

// rewriteStoredFileTextTx is RewriteStoredFileText inside the caller's
// transaction.
func rewriteStoredFileTextTx(ctx context.Context, tx *sql.Tx, changes []StoredFileText) error {
	if len(changes) == 0 {
		return nil
	}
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

// CommittedRedactorVersion returns the redaction rules version the committed
// run's stored text was written under, or ErrNoCommittedRun.
func (r *Registry) CommittedRedactorVersion(ctx context.Context) (int, error) {
	v, err := committedRedactorVersion(ctx, r.db)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoCommittedRun
	}
	if err != nil {
		return 0, fmt.Errorf("registry: redactor version: %w", err)
	}
	return v, nil
}

func committedRedactorVersion(ctx context.Context, q querier) (int, error) {
	var v int
	err := q.QueryRowContext(ctx, `SELECT redactor_version FROM index_runs WHERE committed = 1`).Scan(&v)
	return v, err
}

// RewriteStoredText redacts the committed run's stored text again when it was
// written under rules older than version, and records version on the run.
// In one write transaction it rewrites each file's searchable text whose
// redact(path, text) differs (files_fts, file_text and the file's definition
// rows, as RewriteStoredFileText does) and every symbol signature and doc
// through the installed symbol text redactor. It returns how many files'
// text changed; a run already at version or later is left alone and reads 0.
// With no committed run there is nothing to rewrite.
func (r *Registry) RewriteStoredText(ctx context.Context, redact func(path, text string) string, version int) (int, error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: rewrite stored text: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// Read under the write lock, so a writer that committed between the
	// caller's check and now is seen.
	current, err := committedRedactorVersion(ctx, tx)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("registry: rewrite stored text: %w", err)
	}
	if current >= version {
		return 0, nil
	}
	changes, err := storedFileTextChanges(ctx, tx, redact)
	if err != nil {
		return 0, err
	}
	if err := rewriteStoredFileTextTx(ctx, tx, changes); err != nil {
		return 0, err
	}
	symbols, err := rewriteSymbolTextTx(ctx, tx)
	if err != nil {
		return 0, err
	}
	// The version is recorded even when nothing changed; the sequence moves
	// only when text did, so a reader's cached answers are dropped then.
	bump := 0
	if len(changes) > 0 || symbols > 0 {
		bump = 1
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE index_runs SET redactor_version = ?, mutation_seq = mutation_seq + ? WHERE committed = 1`,
		version, bump); err != nil {
		return 0, fmt.Errorf("registry: rewrite stored text: record version: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("registry: rewrite stored text: commit: %w", err)
	}
	return len(changes), nil
}

// rewriteSymbolTextTx passes every stored signature and doc through
// redactSymbolText, writes back the ones it changes and returns how many.
func rewriteSymbolTextTx(ctx context.Context, tx *sql.Tx) (int, error) {
	// Unwired, redactSymbolText would blank every stored signature and doc.
	if symbolTextRedactor == nil {
		return 0, fmt.Errorf("registry: rewrite symbol text: %w", ErrNoRedactor)
	}
	type change struct {
		id       int64
		sig, doc string
	}
	var changes []change
	rows, err := tx.QueryContext(ctx,
		`SELECT id, COALESCE(signature, ''), COALESCE(doc, '') FROM symbols
		  WHERE signature IS NOT NULL OR doc IS NOT NULL`)
	if err != nil {
		return 0, fmt.Errorf("registry: rewrite symbol text: %w", err)
	}
	for rows.Next() {
		var c change
		var sig, doc string
		if err := rows.Scan(&c.id, &sig, &doc); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("registry: rewrite symbol text: %w", err)
		}
		c.sig, c.doc = redactSymbolText(sig), redactSymbolText(doc)
		if c.sig != sig || c.doc != doc {
			changes = append(changes, c)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, fmt.Errorf("registry: rewrite symbol text: %w", err)
	}
	_ = rows.Close()
	if len(changes) == 0 {
		return 0, nil
	}
	stmt, err := tx.PrepareContext(ctx,
		`UPDATE symbols SET signature = NULLIF(?, ''), doc = NULLIF(?, '') WHERE id = ?`)
	if err != nil {
		return 0, fmt.Errorf("registry: rewrite symbol text: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	for _, c := range changes {
		if _, err := stmt.ExecContext(ctx, c.sig, c.doc, c.id); err != nil {
			return 0, fmt.Errorf("registry: rewrite symbol %d: %w", c.id, err)
		}
	}
	return len(changes), nil
}
