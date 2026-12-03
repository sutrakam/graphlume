package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func openPair(t *testing.T) (a, b *DB) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "w.db")
	a, err := Open(ctx, Options{Path: path, BusyTimeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	if _, err := a.ExecContext(ctx, `CREATE TABLE t (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	// A second handle stands in for a second process.
	b, err = Open(ctx, Options{Path: path, BusyTimeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return a, b
}

// BeginWrite takes the write lock at BEGIN, so a second writer is refused at
// its own BEGIN (after busy_timeout) rather than mid-transaction with
// SQLITE_BUSY_SNAPSHOT, which busy_timeout cannot help.
func TestBeginWriteTakesTheLockAtBegin(t *testing.T) {
	ctx := context.Background()
	a, b := openPair(t)
	tx, err := a.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()

	start := time.Now()
	tx2, err := b.BeginWrite(ctx)
	if err == nil {
		_ = tx2.Rollback()
		t.Fatal("a second BeginWrite succeeded while another connection held the write lock")
	}
	if !isBusy(err) {
		t.Fatalf("second BeginWrite: %v, want SQLITE_BUSY", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("second BeginWrite waited %s, want about busy_timeout", time.Since(start))
	}
}

// Reads never queue behind the writer.
func TestReadsDoNotWaitForTheWriter(t *testing.T) {
	ctx := context.Background()
	a, b := openPair(t)
	tx, err := a.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO t VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	for _, db := range []*DB{a, b} {
		rtx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			t.Fatalf("read transaction while a write is open: %v", err)
		}
		var n int
		if err := rtx.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		_ = rtx.Rollback()
		if n != 0 {
			t.Fatalf("a reader saw %d uncommitted rows", n)
		}
	}
}

// The writer connection carries the same per-connection pragmas as the pool.
func TestWriterConnectionHasForeignKeysAndJournalLimit(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "fk.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if !db.SeparateWriter() {
		t.Fatal("an on-disk writable store has no separate writer pool")
	}
	var fk int
	var limit int64
	if err := db.Writer().QueryRowContext(ctx, `SELECT foreign_keys FROM pragma_foreign_keys`).Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if err := db.Writer().QueryRowContext(ctx, `PRAGMA journal_size_limit`).Scan(&limit); err != nil {
		t.Fatal(err)
	}
	if fk != 1 || limit != JournalSizeLimitBytes {
		t.Fatalf("writer connection: foreign_keys=%d journal_size_limit=%d", fk, limit)
	}
}

// In-memory, read-only and single-connection stores have no second pool;
// BeginWrite uses the one they have.
func TestBeginWriteWithoutASeparatePool(t *testing.T) {
	ctx := context.Background()
	for name, opts := range map[string]Options{
		"memory": {},
		"single": {Path: filepath.Join(t.TempDir(), "s.db"), SingleConn: true},
	} {
		db, err := Open(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		if db.SeparateWriter() {
			t.Errorf("%s: unexpected separate writer pool", name)
		}
		tx, err := db.BeginWrite(ctx)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_ = tx.Rollback()
		_ = db.Close()
	}
}
