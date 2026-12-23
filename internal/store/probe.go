package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// ProbeTables reads the first row of every ordinary table in the index from
// the table itself (NOT INDEXED: a covering index would answer instead): the
// table's root page and the first page below it. It is O(number of tables),
// not O(index size) like quick_check, so a command that otherwise touches
// only a few tables can afford it. A damaged root page fails here with
// SQLite's corruption error (IsCorrupt), wrapped as ErrCorrupt for path; an
// incremental index with nothing to change read only the file and run tables
// and said "up to date" over an edges table every later command refused.
func ProbeTables(ctx context.Context, db *sql.DB, path string) error {
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND sql NOT LIKE 'CREATE VIRTUAL%'`)
	if err != nil {
		return wrapCorrupt(err, path)
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			_ = rows.Close()
			return wrapCorrupt(err, path)
		}
		names = append(names, n)
	}
	if err := rows.Close(); err != nil {
		return wrapCorrupt(err, path)
	}
	if err := rows.Err(); err != nil {
		return wrapCorrupt(err, path)
	}
	for _, n := range names {
		var one int
		q := `SELECT 1 FROM "` + strings.ReplaceAll(n, `"`, `""`) + `" NOT INDEXED LIMIT 1`
		if err := db.QueryRowContext(ctx, q).Scan(&one); err != nil && err != sql.ErrNoRows {
			if IsCorrupt(err) {
				return &ErrCorrupt{Path: path, Cause: fmt.Errorf("table %s: %w", n, err)}
			}
			return fmt.Errorf("read table %s: %w", n, err)
		}
	}
	return nil
}

func wrapCorrupt(err error, path string) error {
	if IsCorrupt(err) {
		return &ErrCorrupt{Path: path, Cause: err}
	}
	return err
}
