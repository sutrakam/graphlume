package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// HumanTables are the tables whose rows people or their agents wrote, not
// the indexer: a rebuild cannot recreate them, so every path that replaces an
// index file (init --force, index pull, snapshot pull) carries them into the
// new one. Notes are keyed by a symbol's stable key and content digest, never
// by a run, so a carried note reads current, stale or orphaned against the
// new index as it is.
var HumanTables = []string{"invariants", "agent_notes", "llm_notes"}

// NoteTables are the HumanTables an agent writes about symbols (the note and
// annotate actions). A pulled index's own rows in them are another machine's
// agents' text: they are dropped before this machine's are carried in
// (ClearNoteTables).
var NoteTables = []string{"agent_notes", "llm_notes"}

// ClearNoteTables deletes every row of NoteTables in db, in one write
// transaction. A table db lacks is skipped.
func ClearNoteTables(ctx context.Context, db *DB) error {
	// The tables are looked up before the transaction holds the writer's
	// one connection.
	var present []string
	for _, table := range NoteTables {
		cols, err := tableColumns(ctx, db.Writer(), table)
		if err != nil {
			return err
		}
		if len(cols) > 0 {
			present = append(present, table)
		}
	}
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("clear notes: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, table := range present {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+quoteIdent(table)); err != nil { //nolint:gosec // G202: table ranges over the constant NoteTables, quoted
			return fmt.Errorf("clear %s: %w", table, err)
		}
	}
	return tx.Commit()
}

// CarryHumanTables is CarryHumanTablesByTable's total.
func CarryHumanTables(ctx context.Context, from *sql.DB, to *DB) (int, error) {
	by, err := CarryHumanTablesByTable(ctx, from, to)
	n := 0
	for _, c := range by {
		n += c
	}
	return n, err
}

// CarryHumanTablesByTable copies the rows of every table in HumanTables from one
// database into another, inside one write transaction on to's writer. Only the
// columns both schemas share are copied, so an index written by an older or
// newer build still hands over what it has; a column the new schema has and
// the old one lacks takes its default. A row already present in to (same
// key), or one the new schema's constraints refuse, is left out. A table
// missing on either side carries nothing. rows is the number inserted, per
// table.
func CarryHumanTablesByTable(ctx context.Context, from *sql.DB, to *DB) (rows map[string]int, err error) {
	type batch struct {
		table string
		cols  []string
		vals  [][]any
	}
	rows = map[string]int{}
	var batches []batch
	for _, table := range HumanTables {
		src, err := tableColumns(ctx, from, table)
		if err != nil {
			return nil, err
		}
		dst, err := tableColumns(ctx, to.Writer(), table)
		if err != nil {
			return nil, err
		}
		var cols []string
		for _, c := range src {
			// An agent note's id is only its row number: the new index numbers
			// it again, so a carried note never collides with one already there.
			if table == "agent_notes" && c == "id" {
				continue
			}
			if containsString(dst, c) {
				cols = append(cols, c)
			}
		}
		if len(cols) == 0 {
			continue
		}
		vals, err := readColumns(ctx, from, table, cols)
		if err != nil {
			return nil, err
		}
		if len(vals) > 0 {
			batches = append(batches, batch{table: table, cols: cols, vals: vals})
		}
	}
	if len(batches) == 0 {
		return rows, nil
	}

	tx, err := to.BeginWrite(ctx)
	if err != nil {
		return nil, fmt.Errorf("carry human tables: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	for _, b := range batches {
		quoted := make([]string, len(b.cols))
		for i, c := range b.cols {
			quoted[i] = quoteIdent(c)
		}
		q := fmt.Sprintf(`INSERT OR IGNORE INTO %s (%s) VALUES (%s)`, quoteIdent(b.table), //nolint:gosec // G201: table and column names come from sqlite_schema and are quoted by quoteIdent
			strings.Join(quoted, ", "), strings.TrimSuffix(strings.Repeat("?, ", len(b.cols)), ", "))
		stmt, err := tx.PrepareContext(ctx, q)
		if err != nil {
			return nil, fmt.Errorf("carry %s: %w", b.table, err)
		}
		for _, v := range b.vals {
			res, err := stmt.ExecContext(ctx, v...)
			if err != nil {
				_ = stmt.Close()
				return nil, fmt.Errorf("carry %s: %w", b.table, err)
			}
			if n, _ := res.RowsAffected(); n > 0 {
				rows[b.table] += int(n)
			}
		}
		_ = stmt.Close()
	}
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("carry human tables: %w", err)
	}
	return rows, nil
}

// tableColumns is the column names of table, or nil when db has no such table.
func tableColumns(ctx context.Context, db *sql.DB, table string) ([]string, error) {
	rs, err := db.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return nil, fmt.Errorf("read the columns of %s: %w", table, err)
	}
	defer func() { _ = rs.Close() }()
	var cols []string
	for rs.Next() {
		var c string
		if err := rs.Scan(&c); err != nil {
			return nil, err
		}
		cols = append(cols, c)
	}
	return cols, rs.Err()
}

func readColumns(ctx context.Context, db *sql.DB, table string, cols []string) ([][]any, error) {
	quoted := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = quoteIdent(c)
	}
	rs, err := db.QueryContext(ctx, fmt.Sprintf(`SELECT %s FROM %s`, strings.Join(quoted, ", "), quoteIdent(table)))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", table, err)
	}
	defer func() { _ = rs.Close() }()
	var out [][]any
	for rs.Next() {
		v := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range v {
			ptrs[i] = &v[i]
		}
		if err := rs.Scan(ptrs...); err != nil {
			return nil, fmt.Errorf("read %s: %w", table, err)
		}
		out = append(out, v)
	}
	return out, rs.Err()
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
