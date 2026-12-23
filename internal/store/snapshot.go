package store

import (
	"context"
	"database/sql"
	"errors"
	"sync"
)

type snapshotKey struct{}

// errNoSnapshotSlot is Snapshot's answer when every connection a snapshot
// may hold is held: the call then reads without one.
var errNoSnapshotSlot = errors.New("store: no reader connection free for a snapshot")

// Snapshot begins a read transaction on the reader pool and pins it to the
// state of the file at this moment: SQLite takes its read snapshot at the first
// read of a deferred transaction, so one is made here. The caller ends it with
// release. A write that commits afterwards is not visible through it.
//
// Snapshots hold at most one fewer connection than the reader pool has
// (snapSlots), so a read inside a call that needs a connection of its own
// (a raw connection, a read outside ReadTx) always finds one, however many
// calls run. When none is free Snapshot fails at once, never waits, and the
// call reads without one.
func (d *DB) Snapshot(ctx context.Context) (*sql.Tx, func(), error) {
	if d.snapSlots == nil {
		return nil, nil, errNoSnapshotSlot
	}
	select {
	case d.snapSlots <- struct{}{}:
	default:
		return nil, nil, errNoSnapshotSlot
	}
	free := func() { <-d.snapSlots }
	tx, err := d.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		free()
		return nil, nil, err
	}
	var one int
	if err := tx.QueryRowContext(ctx, "SELECT 1 FROM sqlite_master LIMIT 1").Scan(&one); err != nil && err != sql.ErrNoRows {
		_ = tx.Rollback()
		free()
		return nil, nil, err
	}
	var once sync.Once
	return tx, func() {
		once.Do(func() {
			_ = tx.Rollback()
			free()
		})
	}, nil
}

// heldSnapshot is a call's snapshot and the store it was taken on.
type heldSnapshot struct {
	db *DB
	tx *sql.Tx
}

// WithSnapshot returns a context whose reads through this store's QueryContext
// and QueryRowContext run inside tx, so every read a call makes sees one state.
// It binds this store alone: a read of another store under the same context
// (an estate member's index, a dependency index) goes to that store, never
// into this one's transaction.
func (d *DB) WithSnapshot(ctx context.Context, tx *sql.Tx) context.Context {
	return context.WithValue(ctx, snapshotKey{}, heldSnapshot{db: d, tx: tx})
}

func (d *DB) snapshotFrom(ctx context.Context) *sql.Tx {
	if h, _ := ctx.Value(snapshotKey{}).(heldSnapshot); h.db == d {
		return h.tx
	}
	return nil
}

// QueryContext reads inside the context's snapshot when it carries one.
func (d *DB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if tx := d.snapshotFrom(ctx); tx != nil {
		return tx.QueryContext(ctx, query, args...)
	}
	return d.DB.QueryContext(ctx, query, args...)
}

// QueryRowContext reads inside the context's snapshot when it carries one.
func (d *DB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if tx := d.snapshotFrom(ctx); tx != nil {
		return tx.QueryRowContext(ctx, query, args...)
	}
	return d.DB.QueryRowContext(ctx, query, args...)
}

// InSnapshot reports whether ctx carries a call's snapshot, of any store.
func InSnapshot(ctx context.Context) bool {
	h, _ := ctx.Value(snapshotKey{}).(heldSnapshot)
	return h.tx != nil
}

// Reader is the read surface of a read transaction.
type Reader interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// ReadTx opens a read-only transaction for reads that must see one state of
// the file. Under a context that carries a call's snapshot it is that
// snapshot: the reads see the call's state and take no connection of their
// own, which a pool the snapshot holds may not have free. End it with the
// returned function, which leaves a snapshot to its owner.
func (d *DB) ReadTx(ctx context.Context) (Reader, func(), error) {
	if tx := d.snapshotFrom(ctx); tx != nil {
		return tx, func() {}, nil
	}
	tx, err := d.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, nil, err
	}
	// Read-only transaction: Rollback is the normal release, its error is moot.
	return tx, func() { _ = tx.Rollback() }, nil
}

// CanSnapshot reports whether a call can hold a snapshot without starving the
// store of connections: a store with a separate writer, or a read-only store
// of a file, whose reader pool has a connection to spare beside the snapshots
// (see Snapshot).
func (d *DB) CanSnapshot() bool { return d.snapSlots != nil }
