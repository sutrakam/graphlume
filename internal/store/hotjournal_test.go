package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// deadTransaction returns a database file as a process killed inside a
// transaction leaves it: one committed row, part of an uncommitted change
// already in the file, and the rollback journal that undoes it.
func deadTransaction(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "index.db")
	db, err := sql.Open("sqlite", "file:"+src+"?_pragma=journal_mode(DELETE)&_pragma=cache_size(2)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		`CREATE TABLE t (n INTEGER, pad BLOB)`,
		`INSERT INTO t VALUES (1, zeroblob(200000))`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE t SET n = 2, pad = randomblob(200000)`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO t VALUES (3, randomblob(400000))`); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "index.db")
	for _, suffix := range []string{"", "-journal"} {
		b, err := os.ReadFile(src + suffix) //nolint:gosec // this test's own files
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst+suffix, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

// An index whose writer was killed outside WAL mode opens for reading, and
// holds what was committed and nothing else.
func TestReadOnlyOpenAfterAKilledRollbackTransaction(t *testing.T) {
	ctx := context.Background()
	path := deadTransaction(t)
	ro, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	var n int
	err = ro.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&n)
	_ = ro.Close()
	if !needsRollback(err) {
		t.Fatalf("the file does not need a rollback, so this test shows nothing: %v", err)
	}

	db, err := Open(ctx, Options{Path: path, ReadOnly: true})
	if err != nil {
		t.Fatalf("read-only open after the kill: %v", err)
	}
	defer func() { _ = db.Close() }()
	var rows, sum int
	if err := db.QueryRowContext(ctx, `SELECT count(*), sum(n) FROM t`).Scan(&rows, &sum); err != nil || rows != 1 || sum != 1 {
		t.Errorf("rows %d, sum %d, %v; want the one committed row", rows, sum, err)
	}
	var verdict string
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&verdict); err != nil || verdict != "ok" {
		t.Errorf("quick_check: %q, %v", verdict, err)
	}
}
