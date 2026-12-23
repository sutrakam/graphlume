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
	sctx := db.WithSnapshot(ctx, tx)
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

// TestReadOnlyStoreHoldsASnapshot: a read-only store of a file, which is how
// serve reads the index, pins one state while another handle writes; with
// one connection it holds none.
func TestReadOnlyStoreHoldsASnapshot(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "r.db")
	prev := runtime.GOMAXPROCS(2)
	w, err := Open(ctx, Options{Path: path})
	if err != nil {
		runtime.GOMAXPROCS(prev)
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	if _, err := w.Writer().ExecContext(ctx, `CREATE TABLE t (v INTEGER); INSERT INTO t VALUES (1)`); err != nil {
		runtime.GOMAXPROCS(prev)
		t.Fatal(err)
	}
	ro, err := Open(ctx, Options{Path: path, ReadOnly: true})
	single, err2 := Open(ctx, Options{Path: path, ReadOnly: true, SingleConn: true})
	runtime.GOMAXPROCS(prev)
	if err != nil || err2 != nil {
		t.Fatal(err, err2)
	}
	t.Cleanup(func() { _ = ro.Close(); _ = single.Close() })
	if single.CanSnapshot() {
		t.Fatal("a one-connection read-only store must not hold a snapshot")
	}
	if !ro.CanSnapshot() {
		t.Fatal("a read-only store with two connections can hold a snapshot")
	}
	tx, release, err := ro.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sctx := ro.WithSnapshot(ctx, tx)
	if _, err := w.Writer().ExecContext(ctx, `UPDATE t SET v = 2`); err != nil {
		t.Fatal(err)
	}
	read := func(ctx context.Context) int {
		var v int
		if err := ro.QueryRowContext(ctx, `SELECT v FROM t`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := read(sctx); v != 1 {
		t.Fatalf("a read under the snapshot saw %d, want the 1 it began with", v)
	}
	if v := read(ctx); v != 2 {
		t.Fatalf("a read outside the snapshot saw %d, want the committed 2", v)
	}
	release()
	if v := read(ctx); v != 2 {
		t.Fatalf("after release the store reads %d, want 2", v)
	}
}

// TestSnapshotBindsItsOwnStore: a context that carries one store's snapshot
// does not route another store's reads into it. A call that reads a second
// index (an estate member's) reads that index.
func TestSnapshotBindsItsOwnStore(t *testing.T) {
	ctx := context.Background()
	prev := runtime.GOMAXPROCS(2)
	a, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "a.db")})
	b, err2 := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "b.db")})
	runtime.GOMAXPROCS(prev)
	if err != nil || err2 != nil {
		t.Fatal(err, err2)
	}
	t.Cleanup(func() { _ = a.Close(); _ = b.Close() })
	for db, v := range map[*DB]string{a: "a", b: "b"} {
		if _, err := db.Writer().ExecContext(ctx, `CREATE TABLE t (v TEXT); INSERT INTO t VALUES (?)`, v); err != nil {
			t.Fatal(err)
		}
	}
	tx, release, err := a.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	sctx := a.WithSnapshot(ctx, tx)
	for db, want := range map[*DB]string{a: "a", b: "b"} {
		var got string
		if err := db.QueryRowContext(sctx, `SELECT v FROM t`).Scan(&got); err != nil || got != want {
			t.Errorf("store %s read %q under a's snapshot (%v)", want, got, err)
		}
		r, end, err := db.ReadTx(sctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.QueryRowContext(sctx, `SELECT v FROM t`).Scan(&got); err != nil || got != want {
			t.Errorf("store %s read %q in a read transaction under a's snapshot (%v)", want, got, err)
		}
		end()
	}
}
