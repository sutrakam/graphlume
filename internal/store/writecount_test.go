package store

import (
	"context"
	"testing"
	"time"
)

func writeCount(t *testing.T, db *DB) int64 {
	t.Helper()
	n, ok := db.WriteCount(context.Background())
	if !ok {
		t.Fatal("the store cannot count its writes")
	}
	return n
}

// WriteCount moves with every row the writer connection changes, a
// trigger's rows and a rolled-back transaction's included, stands still
// across reads and statements that change nothing, and is not lost when the
// writer connection is replaced.
func TestWriteCountFollowsTheWriterConnection(t *testing.T) {
	ctx := context.Background()
	db, path := passStore(t, 5*time.Second)
	for _, q := range []string{
		`CREATE TABLE log (v INTEGER)`,
		`CREATE TRIGGER t_ins AFTER INSERT ON t BEGIN INSERT INTO log (v) VALUES (NEW.v); END`,
	} {
		if _, err := db.ExecWrite(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	base := writeCount(t, db)
	if n := passRowCount(t, ctx, db); n != 0 {
		t.Fatalf("%d rows before any insert", n)
	}
	if _, err := db.ExecWrite(ctx, `UPDATE t SET v = v + 1 WHERE v = 99`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecWrite(ctx, `DELETE FROM t WHERE v = 99`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := writeCount(t, db); got != base {
		t.Errorf("the count moved by %d across reads, an empty transaction and statements that matched no row", got-base)
	}

	if err := insertRow(ctx, db, 1, true); err != nil {
		t.Fatal(err)
	}
	afterInsert := writeCount(t, db)
	if afterInsert-base != 2 {
		t.Errorf("one insert with a trigger moved the count by %d, want 2 (the row and the trigger's)", afterInsert-base)
	}

	if err := insertRow(ctx, db, 2, false); err != nil {
		t.Fatal(err)
	}
	afterRollback := writeCount(t, db)
	if afterRollback <= afterInsert {
		t.Error("a rolled-back write left the count where it was: a pass whose writes were undone would read as one that wrote nothing")
	}

	// A write that ends at its deadline has the writer connection replaced.
	release := heldWriteLock(t, path)
	dctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	_, err = db.ExecWrite(dctx, `INSERT INTO t (v) VALUES (3)`)
	cancel()
	release()
	if err == nil {
		t.Fatal("the write went through while another handle held the write lock")
	}
	if got := writeCount(t, db); got < afterRollback {
		t.Errorf("the count fell from %d to %d when the writer connection was replaced", afterRollback, got)
	}
	before := writeCount(t, db)
	if err := insertRow(ctx, db, 4, true); err != nil {
		t.Fatal(err)
	}
	if got := writeCount(t, db); got-before != 2 {
		t.Errorf("an insert after the connection was replaced moved the count by %d, want 2", got-before)
	}

	// Another handle's writes are not this store's.
	other, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	before = writeCount(t, db)
	if err := insertRow(ctx, other, 5, true); err != nil {
		t.Fatal(err)
	}
	if got := writeCount(t, db); got != before {
		t.Errorf("another handle's write moved this store's count by %d", got-before)
	}
}

// A store with no separate writer connection has no one connection to ask.
func TestWriteCountNeedsASeparateWriter(t *testing.T) {
	ctx := context.Background()
	mem, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mem.Close() }()
	if _, ok := mem.WriteCount(ctx); ok {
		t.Error("an in-memory store claims to count its writes")
	}
}
