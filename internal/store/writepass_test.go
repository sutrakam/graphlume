package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func passStore(t *testing.T, busy time.Duration) (*DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "index.db")
	db, err := Open(context.Background(), Options{Path: path, BusyTimeout: busy})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	tx, err := db.BeginWrite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`CREATE TABLE t (v INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return db, path
}

func passRowCount(t *testing.T, ctx context.Context, db *DB) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM t`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func insertRow(ctx context.Context, db *DB, v int, commit bool) error {
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO t (v) VALUES (?)`, v); err != nil {
		_ = tx.Rollback()
		return err
	}
	if !commit {
		return tx.Rollback()
	}
	return tx.Commit()
}

// TestWritePassJoinsWritesAndReads: writes under the pass's context are
// savepoints of one transaction (a rolled-back one drops only its own part),
// the pass's reads on the reader pool see them, and a reader without the
// context, here or in another process, sees nothing until the commit.
func TestWritePassJoinsWritesAndReads(t *testing.T) {
	ctx := context.Background()
	db, path := passStore(t, 0)
	other, err := Open(ctx, Options{Path: path, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()

	pctx, pass, err := db.BeginPass(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i, commit := range []bool{true, false, true} {
		if err := insertRow(pctx, db, i, commit); err != nil {
			t.Fatal(err)
		}
	}
	if n := passRowCount(t, pctx, db); n != 2 {
		t.Fatalf("the pass reads %d rows, want its own 2", n)
	}
	if n := passRowCount(t, ctx, db); n != 0 {
		t.Fatalf("a reader outside the pass sees %d rows before the commit", n)
	}
	if n := passRowCount(t, ctx, other); n != 0 {
		t.Fatalf("another process sees %d rows before the commit", n)
	}
	if err := pass.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if n := passRowCount(t, ctx, other); n != 2 {
		t.Fatalf("after the commit another process sees %d rows, want 2", n)
	}
	if err := db.CheckpointPassive(ctx); err != nil {
		t.Fatal(err)
	}
}

// TestWritePassRollback: a rolled-back pass leaves nothing, and the writer
// is free afterwards.
func TestWritePassRollback(t *testing.T) {
	ctx := context.Background()
	db, _ := passStore(t, 0)
	pctx, pass, err := db.BeginPass(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := insertRow(pctx, db, 1, true); err != nil {
		t.Fatal(err)
	}
	if err := pass.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := insertRow(ctx, db, 2, true); err != nil {
		t.Fatal(err)
	}
	if n := passRowCount(t, ctx, db); n != 1 {
		t.Fatalf("rows = %d, want 1: the pass's row rolled back", n)
	}
}

// TestWritePassOtherWritersWaitBounded: a writer of this process outside the
// pass waits for it and then writes; one that would wait past the busy
// timeout fails with ErrPassBusy instead of waiting on.
func TestWritePassOtherWritersWaitBounded(t *testing.T) {
	ctx := context.Background()
	db, _ := passStore(t, 200*time.Millisecond)
	_, pass, err := db.BeginPass(ctx)
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	if err := insertRow(ctx, db, 1, true); !errors.Is(err, ErrPassBusy) {
		t.Fatalf("write during a held pass: err = %v, want ErrPassBusy", err)
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("the refused write waited %s", took)
	}
	done := make(chan error, 1)
	go func() { done <- insertRow(ctx, db, 2, true) }()
	time.Sleep(50 * time.Millisecond)
	if err := pass.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("a writer waiting for the pass failed: %v", err)
	}
}

// TestWritePassNeedsSeparateWriter: an in-memory store cannot hold a pass.
func TestWritePassNeedsSeparateWriter(t *testing.T) {
	db, err := Open(context.Background(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, _, err := db.BeginPass(context.Background()); !errors.Is(err, ErrNoWritePass) {
		t.Fatalf("err = %v, want ErrNoWritePass", err)
	}
}

// TestWritePassDoesNotAbsorbOtherWrites: a write on the writer pool without
// the pass's context is never run inside the pass. Straight on the pool it is
// refused; through ExecWrite it waits for the pass and then commits on its
// own, so a pass that rolls back does not take it along.
func TestWritePassDoesNotAbsorbOtherWrites(t *testing.T) {
	ctx := context.Background()
	db, _ := passStore(t, 5*time.Second)
	pctx, pass, err := db.BeginPass(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer().ExecContext(ctx, `INSERT INTO t (v) VALUES (1)`); !errors.Is(err, errPassHeld) {
		t.Fatalf("a write outside the pass straight on the writer: err = %v, want errPassHeld", err)
	}
	if err := db.Writer().QueryRowContext(ctx, `SELECT COUNT(*) FROM t`).Scan(new(int)); !errors.Is(err, errPassHeld) {
		t.Fatalf("a read outside the pass straight on the writer: err = %v, want errPassHeld", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := db.ExecWrite(ctx, `INSERT INTO t (v) VALUES (2)`)
		done <- err
	}()
	if err := insertRow(pctx, db, 3, true); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		t.Fatalf("ExecWrite returned during the pass (err = %v); it must wait", err)
	case <-time.After(50 * time.Millisecond):
	}
	if err := pass.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("ExecWrite after the pass: %v", err)
	}
	var vs []int
	rows, err := db.QueryContext(ctx, `SELECT v FROM t ORDER BY v`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		vs = append(vs, v)
	}
	if len(vs) != 1 || vs[0] != 2 {
		t.Fatalf("rows = %v, want [2]: the pass's row rolled back, the other write kept", vs)
	}
}

// TestWritePassLeavesTheGuardFree: an open pass does not hold the WAL
// guard, so Close is not held up by it and a checkpoint asked for inside the
// pass fails at once instead of waiting on the pass itself.
func TestWritePassLeavesTheGuardFree(t *testing.T) {
	ctx := context.Background()
	db, _ := passStore(t, 0)
	pctx, pass, err := db.BeginPass(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pass.Rollback(ctx) }()
	got := make(chan error, 1)
	go func() { got <- db.CheckpointPassive(pctx) }()
	select {
	case err := <-got:
		if err == nil {
			t.Fatal("a checkpoint inside the pass reported success")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a checkpoint inside the pass is still waiting")
	}
	stopped := make(chan struct{})
	go func() { db.guard.stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("stopping the WAL guard waits for the open pass")
	}
}
