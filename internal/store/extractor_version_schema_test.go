package store

import (
	"context"
	"testing"
)

func TestMigration0013ExtractorVersion(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	onlyMigrations(t, 12)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'ready', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1, 1, 'a.go', 'go', 'h')`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil || len(applied) == 0 || applied[0] != 13 {
		t.Fatalf("applied %v, %v; want v13 first", applied, err)
	}
	var v string
	if err := db.QueryRowContext(ctx, `SELECT extractor_version FROM files WHERE path = 'a.go'`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != "" {
		t.Errorf("a file indexed before v13 has version %q, want empty (unknown: re-parse once)", v)
	}
}
