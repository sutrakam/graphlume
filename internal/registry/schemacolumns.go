package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// SchemaColumn is one row of migration 0004's schema_columns table: one
// statement's claim about one column of one table.
type SchemaColumn struct {
	// Path is the file the statement is in. Filled on reads; ignored on
	// writes, where the file id says which file.
	Path       string `json:"path"`
	Table      string `json:"table"`
	Column     string `json:"column"`
	DataType   string `json:"data_type,omitempty"`
	Origin     string `json:"origin"`
	Operation  string `json:"operation"`
	Framework  string `json:"framework,omitempty"`
	Confidence string `json:"confidence"`
	Caveat     string `json:"caveat,omitempty"`
	Line       int    `json:"line"`
}

var (
	schemaOrigins    = map[string]bool{"snapshot": true, "migration": true, "prisma": true, "orm": true, "sql": true}
	schemaOperations = map[string]bool{"declare": true, "add": true, "alter": true, "drop": true, "rename_from": true, "rename_to": true}
	// schemaConfidences has no exact: a parsed declaration is not compiler
	// proof, and the table's CHECK refuses it too.
	schemaConfidences = map[string]bool{"high": true, "medium": true, "low": true}
)

// validateSchemaColumns refuses a row the table's CHECKs would refuse, with
// the reason, before anything is written.
func validateSchemaColumns(rows []SchemaColumn) error {
	for _, c := range rows {
		switch {
		case c.Table == "" || c.Column == "":
			return fmt.Errorf("registry: schema_columns: table %q column %q", c.Table, c.Column)
		case !schemaOrigins[c.Origin]:
			return fmt.Errorf("registry: schema_columns: %s.%s: origin %q", c.Table, c.Column, c.Origin)
		case !schemaOperations[c.Operation]:
			return fmt.Errorf("registry: schema_columns: %s.%s: operation %q", c.Table, c.Column, c.Operation)
		case !schemaConfidences[c.Confidence]:
			return fmt.Errorf("registry: schema_columns: %s.%s: confidence %q", c.Table, c.Column, c.Confidence)
		case c.Line < 0:
			return fmt.Errorf("registry: schema_columns: %s.%s: line %d", c.Table, c.Column, c.Line)
		}
	}
	return nil
}

const insertSchemaColumnSQL = `
	INSERT INTO schema_columns
		(index_run_id, file_id, table_name, column_name, data_type, origin,
		 operation, framework, confidence, caveat, start_line)
	VALUES (?,?,?,?,?,?,?,?,?,?,?)`

func insertSchemaColumns(ctx context.Context, ex execer, runID, fileID int64, rows []SchemaColumn) error {
	for _, c := range rows {
		if _, err := ex.ExecContext(ctx, insertSchemaColumnSQL, runID, fileID,
			strings.ToLower(c.Table), strings.ToLower(c.Column), c.DataType, c.Origin,
			c.Operation, c.Framework, c.Confidence, c.Caveat, c.Line); err != nil {
			return fmt.Errorf("registry: add schema_columns for file %d: %w", fileID, err)
		}
	}
	return nil
}

// AddSchemaColumns records a file's column facts on the full index path.
func (w *Writer) AddSchemaColumns(ctx context.Context, fileID int64, rows []SchemaColumn) error {
	if w.failed != nil {
		return w.failed
	}
	if len(rows) == 0 {
		return nil
	}
	if fileID == 0 {
		return w.fail(errors.New("registry: AddSchemaColumns: file id must be set"))
	}
	if err := validateSchemaColumns(rows); err != nil {
		return w.fail(err)
	}
	if err := w.ensureTx(ctx); err != nil {
		return err
	}
	if err := insertSchemaColumns(ctx, w.tx, w.runID, fileID, rows); err != nil {
		return w.fail(err)
	}
	return w.rotate(ctx)
}

// AddSchemaColumns records a file's column facts on the incremental path,
// after ReplaceFile has recreated the file row (whose deletion took the old
// rows with it).
func (r *Registry) AddSchemaColumns(ctx context.Context, runID, fileID int64, rows []SchemaColumn) error {
	if len(rows) == 0 {
		return nil
	}
	if fileID == 0 {
		return errors.New("registry: AddSchemaColumns: file id must be set")
	}
	if err := validateSchemaColumns(rows); err != nil {
		return err
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: add schema_columns: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := addSchemaColumnsTx(ctx, tx, runID, fileID, rows); err != nil {
		return err
	}
	return tx.Commit()
}

// addSchemaColumnsTx is AddSchemaColumns on a caller's transaction.
func addSchemaColumnsTx(ctx context.Context, tx *sql.Tx, runID, fileID int64, rows []SchemaColumn) error {
	if len(rows) == 0 {
		return nil
	}
	if fileID == 0 {
		return errors.New("registry: AddSchemaColumns: file id must be set")
	}
	if err := validateSchemaColumns(rows); err != nil {
		return err
	}
	return insertSchemaColumns(ctx, tx, runID, fileID, rows)
}

// TableColumns returns every column fact the run holds for one table,
// ordered by column, then by file and line, so the same index answers the
// same way. An empty result means no statement this index read names a
// column of the table, not that the table has none.
func (r *Registry) TableColumns(ctx context.Context, runID int64, table string) ([]SchemaColumn, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT f.path, c.table_name, c.column_name, c.data_type, c.origin, c.operation,
		       c.framework, c.confidence, c.caveat, c.start_line
		  FROM schema_columns c
		  JOIN files f ON f.id = c.file_id
		 WHERE c.index_run_id = ? AND c.table_name = ?
		 ORDER BY c.column_name, f.path, c.start_line, c.id`,
		runID, strings.ToLower(strings.TrimSpace(table)))
	if err != nil {
		return nil, fmt.Errorf("registry: table columns: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []SchemaColumn
	for rows.Next() {
		var c SchemaColumn
		if err := rows.Scan(&c.Path, &c.Table, &c.Column, &c.DataType, &c.Origin, &c.Operation,
			&c.Framework, &c.Confidence, &c.Caveat, &c.Line); err != nil {
			return nil, fmt.Errorf("registry: table columns: scan: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
