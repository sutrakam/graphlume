package store

import (
	"context"
	"path/filepath"
	"testing"
)

// TestCopyToTakesWhatIsCommitted: the copy holds what was committed, from the
// write-ahead log too, and nothing of a transaction still open; it is a
// database of its own.
func TestCopyToTakesWhatIsCommitted(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	src, err := Open(ctx, Options{Path: filepath.Join(dir, "src.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = src.Close() }()
	if _, err := src.ExecWrite(ctx, `CREATE TABLE t (n INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, err := src.ExecWrite(ctx, `INSERT INTO t VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	tx, err := src.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO t VALUES (2)`); err != nil {
		t.Fatal(err)
	}

	ro, err := Open(ctx, Options{Path: filepath.Join(dir, "src.db"), ReadOnly: true, SingleConn: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ro.Close() }()
	dst := filepath.Join(dir, "a copy? 100%.db")
	if err := ro.CopyTo(ctx, dst); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	cp, err := Open(ctx, Options{Path: dst})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cp.Close() }()
	var n int
	if err := cp.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the copy holds %d rows (%v), want the committed one", n, err)
	}
	var ok string
	if err := cp.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&ok); err != nil || ok != "ok" {
		t.Fatalf("integrity: %q %v", ok, err)
	}
}
