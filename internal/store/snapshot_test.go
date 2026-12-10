package store

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// TestSnapshotLeavesPoolHeadroom: a store whose reader pool has one
// connection holds no snapshot, and one with more holds at most one fewer
// than its pool, so a read inside a call that needs its own connection always
// finds one.
func TestSnapshotLeavesPoolHeadroom(t *testing.T) {
	ctx := context.Background()
	prev := runtime.GOMAXPROCS(1)
	one, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "one.db")})
	runtime.GOMAXPROCS(2)
	two, err2 := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "two.db")})
	runtime.GOMAXPROCS(prev)
	if err != nil || err2 != nil {
		t.Fatal(err, err2)
	}
	t.Cleanup(func() { _ = one.Close(); _ = two.Close() })
	if one.CanSnapshot() {
		t.Fatal("a one-connection reader pool must not hold a snapshot")
	}
	if !two.CanSnapshot() {
		t.Fatal("a two-connection reader pool can hold one snapshot")
	}
	_, release, err := two.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := two.Snapshot(ctx); err == nil {
		t.Fatal("a second snapshot took the pool's last connection")
	}
	done := make(chan error, 1)
	go func() {
		tx, end, err := two.ReadTx(context.Background())
		if err == nil {
			var n int
			err = tx.QueryRowContext(context.Background(), "SELECT 1").Scan(&n)
			end()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a read outside the snapshot waited for a connection")
	}
	release()
	if _, again, err := two.Snapshot(ctx); err != nil {
		t.Fatalf("released slot not reusable: %v", err)
	} else {
		again()
	}
}

// TestReadTxUsesSnapshot: a read transaction opened under a snapshot context
// is the snapshot itself, so it sees the call's state and takes no connection.
func TestReadTxUsesSnapshot(t *testing.T) {
	ctx := context.Background()
	prev := runtime.GOMAXPROCS(2)
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "s.db")})
	runtime.GOMAXPROCS(prev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Writer().ExecContext(ctx, `CREATE TABLE t (v INTEGER); INSERT INTO t VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	tx, release, err := db.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	sctx := WithSnapshot(ctx, tx)
	if _, err := db.Writer().ExecContext(ctx, `UPDATE t SET v = 2`); err != nil {
		t.Fatal(err)
	}
	r, end, err := db.ReadTx(sctx)
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	var v int
	if err := r.QueryRowContext(sctx, `SELECT v FROM t`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatalf("read under the snapshot saw %d, want 1", v)
	}
	if !InSnapshot(sctx) || InSnapshot(ctx) {
		t.Fatal("InSnapshot wrong")
	}
}
