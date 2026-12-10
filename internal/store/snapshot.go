package store

import (
	"context"
	"database/sql"
)

type snapshotKey struct{}

// Snapshot begins a read transaction on the reader pool and pins it to the
// state of the file at this moment: SQLite takes its read snapshot at the first
// read of a deferred transaction, so one is made here. The caller must end it
// with Rollback. A write that commits afterwards is not visible through it.
func (d *DB) Snapshot(ctx context.Context) (*sql.Tx, error) {
	tx, err := d.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	var one int
	if err := tx.QueryRowContext(ctx, "SELECT 1 FROM sqlite_master LIMIT 1").Scan(&one); err != nil && err != sql.ErrNoRows {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}

// WithSnapshot returns a context whose reads through this store's QueryContext
// and QueryRowContext run inside tx, so every read a call makes sees one state.
func WithSnapshot(ctx context.Context, tx *sql.Tx) context.Context {
	return context.WithValue(ctx, snapshotKey{}, tx)
}

func snapshotFrom(ctx context.Context) *sql.Tx {
	tx, _ := ctx.Value(snapshotKey{}).(*sql.Tx)
	return tx
}

// QueryContext reads inside the context's snapshot when it carries one.
func (d *DB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if tx := snapshotFrom(ctx); tx != nil {
		return tx.QueryContext(ctx, query, args...)
	}
	return d.DB.QueryContext(ctx, query, args...)
}

// QueryRowContext reads inside the context's snapshot when it carries one.
func (d *DB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if tx := snapshotFrom(ctx); tx != nil {
		return tx.QueryRowContext(ctx, query, args...)
	}
	return d.DB.QueryRowContext(ctx, query, args...)
}

// CanSnapshot reports whether a call can hold a snapshot without starving the
// store of its only connection: true for a store with a separate writer.
func (d *DB) CanSnapshot() bool { return d.writer != nil }
