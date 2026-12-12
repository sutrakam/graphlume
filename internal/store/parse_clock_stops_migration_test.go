package store

import (
	"context"
	"testing"
)

// TestParseClockStopsMigration: 0047 adds the clock-stop counts on an index
// written before it, keeping every file row, and its down step drops them and
// nothing else.
func TestParseClockStopsMigration(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: t.TempDir() + "/index.db"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	step := migrationVersion(t, "parse_clock_stops")
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations())) // onlyMigrations reads the full list
	onlyMigrations(t, step-1)
	if _, err := Migrate(ctx, db.Writer(), fixedClock()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer().ExecContext(ctx, `SELECT 1 FROM parse_clock_stops`); err == nil {
		t.Fatal("parse_clock_stops exists before 0047")
	}

	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	if _, err := Migrate(ctx, db.Writer(), fixedClock()); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if _, err := db.Writer().ExecContext(ctx,
		`INSERT INTO parse_clock_stops (path, content_hash, limit_us) VALUES ('big.go', 'h1', 4000000)`); err != nil {
		t.Fatal(err)
	}
	var stops int
	if err := db.Writer().QueryRowContext(ctx, `SELECT stops FROM parse_clock_stops WHERE path = 'big.go'`).Scan(&stops); err != nil {
		t.Fatal(err)
	}
	if stops != 1 {
		t.Errorf("a new row counts %d stops, want 1", stops)
	}
	if _, err := db.Writer().ExecContext(ctx,
		`INSERT INTO parse_clock_stops (path, content_hash, limit_us) VALUES ('big.go', 'h2', 1)`); err == nil {
		t.Error("two rows for one path")
	}

	if losses, err := DownLosses(ctx, db.Writer(), step-1); err != nil || len(losses) != 0 {
		t.Errorf("DownLosses over 0047 = %v, %v; want none: a refresh counts the stops again", losses, err)
	}
	if _, err := MigrateDown(ctx, db.Writer(), step-1); err != nil {
		t.Fatalf("down: %v", err)
	}
	if _, err := db.Writer().ExecContext(ctx, `SELECT 1 FROM parse_clock_stops`); err == nil {
		t.Error("parse_clock_stops survived the down step")
	}
	var files int
	if err := db.Writer().QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name = 'files'`).Scan(&files); err != nil || files != 1 {
		t.Errorf("files table after the down step: %d, %v", files, err)
	}
}
