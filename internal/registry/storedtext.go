package registry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
)

// StoredFileText is the searchable text one file should hold in place of what
// an index stores for it now: Text replaces the file's text in file_blobs and
// its files_fts rows.
type StoredFileText struct {
	FileID int64
	Path   string
	Text   string
}

// StoredFileTextChanges reads every file's stored text and returns the files
// whose text rewrite(path, text) changes, with the new text. path is
// files.path; text is what every reader serves (gl_file_blob). files_fts is
// contentless and cannot be read back, so only the served text is judged.
// A text that does not match the SHA-256 file_blobs records for it is an
// error.
//
// It only reads, so it may run on a read-only database.
func (r *Registry) StoredFileTextChanges(ctx context.Context, rewrite func(path, text string) string) ([]StoredFileText, error) {
	return storedFileTexts(ctx, r.db, rewrite, false)
}

// StoredFileTexts is StoredFileTextChanges for every file, changed or not:
// what RebuildStoredFileText needs to index an untrusted index's text again
// from file_blobs alone.
func (r *Registry) StoredFileTexts(ctx context.Context, rewrite func(path, text string) string) ([]StoredFileText, error) {
	return storedFileTexts(ctx, r.db, rewrite, true)
}

// querier is what reading stored text needs: a database or a transaction.
type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func storedFileTextChanges(ctx context.Context, q querier, rewrite func(path, text string) string) ([]StoredFileText, error) {
	return storedFileTexts(ctx, q, rewrite, false)
}

func storedFileTexts(ctx context.Context, q querier, rewrite func(path, text string) string, all bool) ([]StoredFileText, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT f.id, f.path, gl_file_blob(fb.zstd, fb.raw_len), fb.sha256
		  FROM files f
		  JOIN file_blobs fb ON fb.file_id = f.id
		 WHERE EXISTS (SELECT 1 FROM files_fts_map m WHERE m.file_id = f.id)
		 ORDER BY (SELECT min(m.fts_rowid) FROM files_fts_map m WHERE m.file_id = f.id)`)
	if err != nil {
		return nil, fmt.Errorf("registry: stored file text: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []StoredFileText
	for rows.Next() {
		var c StoredFileText
		var served string
		var sum []byte
		if err := rows.Scan(&c.FileID, &c.Path, &served, &sum); err != nil {
			return nil, fmt.Errorf("registry: stored file text: %w", err)
		}
		if h := sha256.Sum256([]byte(served)); !bytes.Equal(h[:], sum) {
			return nil, fmt.Errorf("registry: stored text of %q does not match its recorded SHA-256", c.Path)
		}
		c.Text = rewrite(c.Path, served)
		if all || c.Text != served {
			out = append(out, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("registry: stored file text: %w", err)
	}
	return out, nil
}

// RewriteStoredFileText stores each file's new text in one transaction, as the
// index writer stores it: the file's files_fts rows are deleted and written
// again with the text and its expanded identifiers (a contentless row can
// only be replaced, not updated), file_blobs holds the
// new text, and when the index has definition rows, those of the file's
// functions and methods are rebuilt from the new text.
//
// The same transaction negates the committed run's redactor version, as
// RewriteStoredText does: what the rows held is still in the database file
// until the caller has dropped it and calls ConfirmRedactorVersion. It also
// moves the run's sequence, so that a reader drops answers it has cached.
func (r *Registry) RewriteStoredFileText(ctx context.Context, changes []StoredFileText) error {
	if len(changes) == 0 {
		return nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: rewrite file text: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := rewriteStoredFileTextTx(ctx, tx, changes, false); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE index_runs SET redactor_version = -ABS(redactor_version), mutation_seq = mutation_seq + 1 WHERE committed = 1`); err != nil {
		return fmt.Errorf("registry: rewrite file text: record the clean-up: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("registry: rewrite file text: commit: %w", err)
	}
	return nil
}

// RebuildStoredFileText indexes an untrusted index's text again from texts
// (StoredFileTexts) alone. files_fts and defs_fts are contentless, so what
// they were built from cannot be read back or compared with file_blobs: both
// are emptied and every file's row written again, with file_blobs and the
// definition rows, as RewriteStoredFileText writes a changed file. A row
// built from text file_blobs does not hold is not carried over.
func (r *Registry) RebuildStoredFileText(ctx context.Context, texts []StoredFileText) error {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: rebuild file text: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := rewriteStoredFileTextTx(ctx, tx, texts, true); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("registry: rebuild file text: commit: %w", err)
	}
	return nil
}

// rewriteStoredFileTextTx is RewriteStoredFileText inside the caller's
// transaction. With rebuild, files_fts and defs_fts are emptied first
// (RebuildStoredFileText).
func rewriteStoredFileTextTx(ctx context.Context, tx *sql.Tx, changes []StoredFileText, rebuild bool) error {
	if len(changes) == 0 && !rebuild {
		return nil
	}
	var one int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM defs_fts LIMIT 1`).Scan(&one); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("registry: rewrite file text: definition index: %w", err)
	}
	hasDefs := one == 1
	if rebuild {
		for _, q := range []string{
			`INSERT INTO files_fts (files_fts) VALUES ('delete-all')`,
			`INSERT INTO defs_fts (defs_fts) VALUES ('delete-all')`,
		} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return fmt.Errorf("registry: rebuild file text: %w", err)
			}
		}
	}

	var del, delMap, ins, insMap, text, defDel, defIns *sql.Stmt
	for _, p := range []struct {
		dst  **sql.Stmt
		text string
	}{
		{&del, `DELETE FROM files_fts WHERE rowid IN (SELECT fts_rowid FROM files_fts_map WHERE file_id = ?)`},
		{&delMap, `DELETE FROM files_fts_map WHERE file_id = ?`},
		{&ins, `INSERT INTO files_fts (path, content, expanded) VALUES (?,?,?)`},
		{&insMap, `INSERT INTO files_fts_map (fts_rowid, file_id) VALUES (?,?)`},
		{&text, fileBlobSQL},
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
		if !rebuild { // a rebuild emptied files_fts above
			if _, err := del.ExecContext(ctx, c.FileID); err != nil {
				return fmt.Errorf("registry: rewrite file text of %q: %w", c.Path, err)
			}
		}
		if _, err := delMap.ExecContext(ctx, c.FileID); err != nil {
			return fmt.Errorf("registry: rewrite file text of %q: %w", c.Path, err)
		}
		fileID := c.FileID
		err := writeFileFTS(c.Path, c.Text, "",
			func(p, t, e string) (sql.Result, error) { return ins.ExecContext(ctx, p, t, e) },
			func(rowid int64) error { _, err := insMap.ExecContext(ctx, rowid, fileID); return err })
		if err != nil {
			return fmt.Errorf("registry: rewrite file text of %q: %w", c.Path, err)
		}
		if err := storeFileBlob(ctx, text, c.FileID, c.Text); err != nil {
			return fmt.Errorf("registry: rewrite file text of %q: %w", c.Path, err)
		}
		if !hasDefs {
			// An index without definition rows is backfilled from the
			// stored text, which is now the new text.
			continue
		}
		if !rebuild { // a rebuild emptied defs_fts above
			if _, err := defDel.ExecContext(ctx, c.FileID); err != nil {
				return fmt.Errorf("registry: rewrite definition text of %q: %w", c.Path, err)
			}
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

// fileDefinitionSpans returns the spans of one file's indexed definitions
// (DefinitionSpanOf), as BackfillDefinitionText reads them.
func fileDefinitionSpans(ctx context.Context, tx *sql.Tx, fileID int64) ([]DefinitionSpan, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, name, kind, COALESCE(doc, ''), start_line, end_line, start_col, end_col
		  FROM symbols
		 WHERE file_id = ? AND kind IN (SELECT value FROM json_each(?))
		 ORDER BY id`, fileID, definitionKindsJSON())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []DefinitionSpan
	for rows.Next() {
		var id int64
		var name, kind, doc string
		var start, end, startCol, endCol int
		if err := rows.Scan(&id, &name, &kind, &doc, &start, &end, &startCol, &endCol); err != nil {
			return nil, err
		}
		if sp, ok := spanFromRow(id, name, kind, doc, start, end, startCol, endCol); ok {
			out = append(out, sp)
		}
	}
	return out, rows.Err()
}

// CommittedRedactorVersion returns the redaction rules version the committed
// run's stored text was written under, or ErrNoCommittedRun. It is negative
// while text that was replaced may still be in the file: the rows
// are redacted, and what they held is on pages SQLite has only marked free.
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
// redact(path, text) differs (files_fts, file_blobs and the file's definition
// rows, as RewriteStoredFileText does) and every symbol signature and doc
// through the installed symbol text redactor. It returns how many files'
// text changed; a run already at version or later is left alone and reads 0.
// With no committed run there is nothing to rewrite.
//
// When text changed the version is recorded negated: the caller drops what
// the database file still holds of the old text and then calls
// ConfirmRedactorVersion. A process that dies in between leaves the negated
// version, and the next writable open finishes the work.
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
	if err := rewriteStoredFileTextTx(ctx, tx, changes, false); err != nil {
		return 0, err
	}
	symbols, err := rewriteSymbolTextTx(ctx, tx)
	if err != nil {
		return 0, err
	}
	// The version is recorded even when nothing changed; the sequence moves
	// only when text did, so a reader's cached answers are dropped then.
	bump, stamp := 0, version
	if len(changes) > 0 || symbols > 0 {
		bump, stamp = 1, -version
	}
	if current < 0 {
		stamp = -version // an earlier rewrite's leavings are still there
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE index_runs SET redactor_version = ?, mutation_seq = mutation_seq + ? WHERE committed = 1`,
		stamp, bump); err != nil {
		return 0, fmt.Errorf("registry: rewrite stored text: record version: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("registry: rewrite stored text: commit: %w", err)
	}
	return len(changes), nil
}

// ConfirmRedactorVersion records that nothing of the text RewriteStoredText
// replaced is left in the database file.
func (r *Registry) ConfirmRedactorVersion(ctx context.Context, version int) error {
	if _, err := r.db.ExecWrite(ctx,
		`UPDATE index_runs SET redactor_version = ? WHERE committed = 1 AND redactor_version = ?`, version, -version); err != nil {
		return fmt.Errorf("registry: record redactor version: %w", err)
	}
	return nil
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
