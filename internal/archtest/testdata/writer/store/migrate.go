// Package store stands in for internal/store: a function handed the reader
// pool as a *sql.DB parameter must not write on it.
package store

import (
	"context"
	"database/sql"
)

func writerOf(db *sql.DB) *sql.DB { return db }

// Migrate writes on the pool it was handed.
func Migrate(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `CREATE TABLE t (x)`) // want
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil) // want
	if err != nil {
		return err
	}
	_ = tx.Rollback()
	w := writerOf(db)
	_, err = w.ExecContext(ctx, `CREATE TABLE u (x)`)
	return err
}

// Version only reads.
func Version(ctx context.Context, db *sql.DB) (int, error) {
	var v int
	err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v)
	return v, err
}
