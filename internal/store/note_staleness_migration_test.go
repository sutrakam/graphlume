package store

import (
	"context"
	"database/sql"
	"testing"
)

// TestNoteStalenessMigration: an index written before 0046 keeps every note.
// An agent note keeps its digest and gains no confirm or orphan time; a
// model-written note gains an empty digest, which readers report as
// unverified until it is confirmed. Stepping back drops only the new columns.
func TestNoteStalenessMigration(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: t.TempDir() + "/index.db"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	step := migrationVersion(t, "note_staleness")
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations())) // onlyMigrations reads the full list
	onlyMigrations(t, step-1)
	if _, err := Migrate(ctx, db.Writer(), fixedClock()); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO agent_notes (symbol_key, digest, text, session, created_at) VALUES ('a.go' || char(31) || 'function:Save', 'sym:01', 'saves once', 's1', 10)`,
		`INSERT INTO llm_notes (symbol_key, kind, written_at, id, text, model) VALUES ('a.go' || char(31) || 'function:Save', 'summary', 11, 1, 'saves an order', 'm')`,
	} {
		if _, err := db.Writer().ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	if _, err := Migrate(ctx, db.Writer(), fixedClock()); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	var digest, text string
	var confirmed, orphaned sql.NullInt64
	if err := db.Writer().QueryRowContext(ctx, `SELECT digest, text, confirmed_at, orphaned_at FROM agent_notes`).Scan(&digest, &text, &confirmed, &orphaned); err != nil {
		t.Fatal(err)
	}
	if digest != "sym:01" || text != "saves once" || confirmed.Valid || orphaned.Valid {
		t.Errorf("agent note after upgrade = %q %q %v %v", digest, text, confirmed, orphaned)
	}
	if err := db.Writer().QueryRowContext(ctx, `SELECT digest, text, confirmed_at, orphaned_at FROM llm_notes`).Scan(&digest, &text, &confirmed, &orphaned); err != nil {
		t.Fatal(err)
	}
	if digest != "" || text != "saves an order" || confirmed.Valid || orphaned.Valid {
		t.Errorf("llm note after upgrade = %q %q %v %v; want no digest (unverified)", digest, text, confirmed, orphaned)
	}

	if _, err := MigrateDown(ctx, db.Writer(), step-1); err != nil {
		t.Fatalf("down: %v", err)
	}
	var notes int
	if err := db.Writer().QueryRowContext(ctx, `SELECT (SELECT count(*) FROM agent_notes) + (SELECT count(*) FROM llm_notes)`).Scan(&notes); err != nil {
		t.Fatal(err)
	}
	if notes != 2 {
		t.Errorf("%d notes after the down step, want both kept", notes)
	}
	if _, err := db.Writer().ExecContext(ctx, `SELECT digest FROM llm_notes`); err == nil {
		t.Error("llm_notes.digest survived the down step")
	}
}
