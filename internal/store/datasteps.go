package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/namefold"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// dataSteps are Go rewrites a migration needs that SQL cannot express, keyed
// by the migration's name (NNNN_<name>.sql). applyOne runs a step inside the
// migration's own transaction, after its SQL, so an interrupted upgrade
// leaves neither.
var dataSteps = map[string]func(ctx context.Context, tx *sql.Tx) error{
	"redact_symbol_text": redactStoredSymbolText,
	"name_fold":          backfillNameFold,
	"code_tokenizer":     rebuildFilesFTSAsCode,
	"file_blobs":         moveTextToFileBlobs,
}

// backfillNameFold folds every stored symbol name into name_fold. Rows are
// collected first, for the reason redactStoredSymbolText gives.
func backfillNameFold(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, name FROM symbols`)
	if err != nil {
		return fmt.Errorf("read symbol names: %w", err)
	}
	type change struct {
		id   int64
		fold string
	}
	var changes []change
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan symbol name: %w", err)
		}
		changes = append(changes, change{id, namefold.Fold(name)})
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if len(changes) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx, `UPDATE symbols SET name_fold = ? WHERE id = ?`)
	if err != nil {
		return fmt.Errorf("prepare name fold: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	for _, c := range changes {
		if _, err := stmt.ExecContext(ctx, c.fold, c.id); err != nil {
			return fmt.Errorf("fold symbol %d: %w", c.id, err)
		}
	}
	return nil
}

// redactStoredSymbolText rewrites every stored signature and doc through
// security.RedactSymbolText. Only rows that change are written, and they are
// collected first: updating a table while a cursor over it is open on the same
// connection can revisit rows.
func redactStoredSymbolText(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, COALESCE(signature, ''), COALESCE(doc, '') FROM symbols
		  WHERE signature IS NOT NULL OR doc IS NOT NULL`)
	if err != nil {
		return fmt.Errorf("read symbol text: %w", err)
	}
	type change struct {
		id       int64
		sig, doc string
	}
	var changes []change
	for rows.Next() {
		var c change
		var sig, doc string
		if err := rows.Scan(&c.id, &sig, &doc); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan symbol text: %w", err)
		}
		c.sig, c.doc = security.RedactSymbolText(sig), security.RedactSymbolText(doc)
		if c.sig != sig || c.doc != doc {
			changes = append(changes, c)
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if len(changes) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx,
		`UPDATE symbols SET signature = NULLIF(?, ''), doc = NULLIF(?, '') WHERE id = ?`)
	if err != nil {
		return fmt.Errorf("prepare symbol text rewrite: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	for _, c := range changes {
		if _, err := stmt.ExecContext(ctx, c.sig, c.doc, c.id); err != nil {
			return fmt.Errorf("rewrite symbol %d: %w", c.id, err)
		}
	}
	return nil
}
