package store

import (
	"context"
	"path/filepath"
	"testing"
)

func insertInvariant(t *testing.T, db *DB, title, status string) {
	t.Helper()
	approvedBy := any(nil)
	if status == "approved" {
		approvedBy = "human:test"
	}
	if _, err := db.Writer().ExecContext(context.Background(), `
		INSERT INTO invariants(id, target_kind, target_key, title, body, severity, status, proposed_by, approved_by, created_at, updated_at)
		VALUES (?, 'repo', '*', ?, 'keep handlers free of SQL', 'warn', ?, 'human:test', ?, 1, 1)`,
		"inv_"+title, title, status, approvedBy); err != nil {
		t.Fatal(err)
	}
}

func TestCarryHumanTablesCopiesInvariants(t *testing.T) {
	dir := t.TempDir()
	from := openMigrated(t, filepath.Join(dir, "from.db"))
	to := openMigrated(t, filepath.Join(dir, "to.db"))
	insertInvariant(t, from, "no-db-in-handlers", "approved")
	n, err := CarryHumanTables(context.Background(), from.DB, to.Writer())
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if got := countRows(t, to, "invariants"); got != 1 {
		t.Fatalf("got %d", got)
	}
	// A second carry adds nothing: rows already there are kept as they are.
	if n, err := CarryHumanTables(context.Background(), from.DB, to.Writer()); err != nil || n != 0 {
		t.Fatalf("second carry n=%d err=%v", n, err)
	}
}

func TestCarryHumanTablesEmptyIsNoop(t *testing.T) {
	dir := t.TempDir()
	from := openMigrated(t, filepath.Join(dir, "from.db"))
	to := openMigrated(t, filepath.Join(dir, "to.db"))
	n, err := CarryHumanTables(context.Background(), from.DB, to.Writer())
	if err != nil || n != 0 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}

func TestCarryHumanTablesMissingTableIsNoop(t *testing.T) {
	ctx := context.Background()
	from, err := Open(ctx, Options{}) // no schema at all: an index from before invariants
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = from.Close() }()
	to := openMigrated(t, filepath.Join(t.TempDir(), "to.db"))
	n, err := CarryHumanTables(ctx, from.DB, to.Writer())
	if err != nil || n != 0 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}

func TestCarryHumanTablesSharedColumnsOnly(t *testing.T) {
	ctx := context.Background()
	from, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = from.Close() }()
	// An older or newer schema: one column this build lacks, several it has missing.
	if _, err := from.ExecContext(ctx, `CREATE TABLE invariants (id TEXT PRIMARY KEY, target_kind TEXT, target_key TEXT,
		title TEXT, body TEXT, status TEXT, proposed_by TEXT, approved_by TEXT, created_at INTEGER, updated_at INTEGER, extra TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := from.ExecContext(ctx, `INSERT INTO invariants VALUES ('inv_a','file','a.go','t','b','approved','human:x','human:x',1,1,'z')`); err != nil {
		t.Fatal(err)
	}
	to := openMigrated(t, filepath.Join(t.TempDir(), "to.db"))
	n, err := CarryHumanTables(ctx, from.DB, to.Writer())
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	var sev string
	if err := to.QueryRowContext(ctx, `SELECT severity FROM invariants WHERE id = 'inv_a'`).Scan(&sev); err != nil || sev != "warn" {
		t.Fatalf("severity=%q err=%v", sev, err)
	}
}
