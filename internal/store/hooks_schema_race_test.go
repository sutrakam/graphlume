package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A newer build that upgrades hooks.db between this build's version check
// and its write keeps its version: this build's migration reads the version
// again under the write lock, refuses the newer file, and never writes a
// lower version over a higher one.
func TestHooksMigrationNeverDowngradesANewerFile(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "hooks.db")
	db, err := Open(ctx, Options{Path: path, SingleConn: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, hooksV1DDL); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	afterHooksVersionRead = func() {
		other, err := Open(ctx, Options{Path: path, SingleConn: true})
		if err != nil {
			t.Error(err)
			return
		}
		defer other.Close()
		if _, err := other.ExecContext(ctx, `UPDATE schema_version SET version = ? WHERE id = 1`, HooksSchemaVersion+1); err != nil {
			t.Error(err)
		}
	}
	defer func() { afterHooksVersionRead = nil }()

	rw, err := OpenHooksDB(ctx, path, time.Second)
	if err == nil {
		_ = rw.Close()
		t.Fatal("opened a hooks.db a newer build had upgraded")
	}
	if !strings.Contains(err.Error(), "upgrade graphlume") {
		t.Errorf("error does not name the newer schema: %v", err)
	}
	afterHooksVersionRead = nil

	check, err := Open(ctx, Options{Path: path, ReadOnly: true, SingleConn: true})
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var v int
	if err := check.QueryRowContext(ctx, `SELECT version FROM schema_version WHERE id = 1`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != HooksSchemaVersion+1 {
		t.Fatalf("version %d after the race, want the newer build's %d", v, HooksSchemaVersion+1)
	}
}

// A single-connection writable store (hooks.db) begins its write
// transactions IMMEDIATE, as the writer pool of an index does: a second
// writer waits for the lock at BEGIN, so what it reads inside the
// transaction cannot change before it writes.
func TestSingleConnWritableStoreBeginsImmediate(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "hooks.db")
	a, err := Open(ctx, Options{Path: path, SingleConn: true})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, err := a.ExecContext(ctx, `CREATE TABLE t (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	b, err := Open(ctx, Options{Path: path, SingleConn: true, BusyTimeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	txA, err := a.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = txA.Rollback() }()
	txB, err := b.BeginWrite(ctx)
	if err == nil {
		_ = txB.Rollback()
		t.Fatal("a second write transaction began while another held the write lock")
	}
	if !IsBusy(err) {
		t.Fatalf("want a busy error at BEGIN, got %v", err)
	}
}
