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
	n, err := CarryHumanTables(context.Background(), from.DB, to)
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if got := countRows(t, to, "invariants"); got != 1 {
		t.Fatalf("got %d", got)
	}
	// A second carry adds nothing: rows already there are kept as they are.
	if n, err := CarryHumanTables(context.Background(), from.DB, to); err != nil || n != 0 {
		t.Fatalf("second carry n=%d err=%v", n, err)
	}
}

func TestCarryHumanTablesEmptyIsNoop(t *testing.T) {
	dir := t.TempDir()
	from := openMigrated(t, filepath.Join(dir, "from.db"))
	to := openMigrated(t, filepath.Join(dir, "to.db"))
	n, err := CarryHumanTables(context.Background(), from.DB, to)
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
	n, err := CarryHumanTables(ctx, from.DB, to)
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
	n, err := CarryHumanTables(ctx, from.DB, to)
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	var sev string
	if err := to.QueryRowContext(ctx, `SELECT severity FROM invariants WHERE id = 'inv_a'`).Scan(&sev); err != nil || sev != "warn" {
		t.Fatalf("severity=%q err=%v", sev, err)
	}
}

// TestCarryHumanTablesCopiesNotes: agent and annotate notes are carried with
// their digests; an agent note is numbered again by the new index, so one
// already there under the same id is not a reason to drop it. ClearNoteTables
// empties both tables and leaves invariants alone.
func TestCarryHumanTablesCopiesNotes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	from := openMigrated(t, filepath.Join(dir, "from.db"))
	to := openMigrated(t, filepath.Join(dir, "to.db"))
	insertInvariant(t, from, "no-db-in-handlers", "approved")
	for _, db := range []*DB{from, to} {
		if _, err := db.Writer().ExecContext(ctx, `INSERT INTO agent_notes (id, symbol_key, digest, text, created_at) VALUES (1, 'k', 'sym:01', 'a note', 1)`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := from.Writer().ExecContext(ctx, `INSERT INTO llm_notes (symbol_key, kind, written_at, id, text, digest) VALUES ('k', 'summary', 1, 1, 'saves', 'sym:01')`); err != nil {
		t.Fatal(err)
	}
	by, err := CarryHumanTablesByTable(ctx, from.DB, to)
	if err != nil {
		t.Fatal(err)
	}
	if by["invariants"] != 1 || by["agent_notes"] != 1 || by["llm_notes"] != 1 {
		t.Fatalf("carried %v, want one row of each", by)
	}
	if got := countRows(t, to, "agent_notes"); got != 2 {
		t.Errorf("agent_notes has %d rows, want the carried note beside the one already there", got)
	}
	var digest string
	if err := to.Writer().QueryRowContext(ctx, `SELECT digest FROM llm_notes`).Scan(&digest); err != nil || digest != "sym:01" {
		t.Errorf("llm note digest = %q, %v", digest, err)
	}
	if err := ClearNoteTables(ctx, to); err != nil {
		t.Fatal(err)
	}
	if countRows(t, to, "agent_notes")+countRows(t, to, "llm_notes") != 0 || countRows(t, to, "invariants") != 1 {
		t.Error("ClearNoteTables did not clear just the notes")
	}
}
