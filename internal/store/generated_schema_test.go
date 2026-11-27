package store

import (
	"context"
	"errors"
	"testing"
)

func insertGenerated(t *testing.T, db *DB, fileID int64, ordinal int, source string) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), `
		INSERT INTO generated_from(index_run_id, file_id, ordinal, generator, source_path, marker_line, source_line)
		SELECT index_run_id, id, ?, 'protoc-gen-go', ?, 1, 5 FROM files WHERE id = ?`,
		ordinal, source, fileID); err != nil {
		t.Fatalf("insert generated_from for file %d: %v", fileID, err)
	}
}

// TestMigration0003UpDown: up, an index written by the v2 build gains
// generated_from and keeps its run; down, the v2 build refuses the upgraded
// index and leaves it exactly as found.
func TestMigration0003UpDown(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	onlyMigrations(t, 2)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	if v, _ := SchemaVersion(ctx, db.DB); v != 2 {
		t.Fatalf("v2 build wrote schema v%d", v)
	}
	if tableExists(t, db, "generated_from") {
		t.Fatal("the v2 schema already has generated_from")
	}
	seedRunFileSymbols(t, db.DB)

	// Up: the current build.
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	latest, err := LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	if latest < 3 {
		t.Fatalf("this build ships schema v%d; generated_from is v3", latest)
	}
	var outdated *ErrSchemaOutdated
	if err := CheckVersion(ctx, db.DB); !errors.As(err, &outdated) {
		t.Fatalf("CheckVersion on the v2 index = %v, want ErrSchemaOutdated", err)
	}
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil {
		t.Fatalf("upgrade to v3: %v", err)
	}
	if len(applied) == 0 || applied[0] != 3 {
		t.Fatalf("applied %v, want v3 first", applied)
	}
	if !tableExists(t, db, "generated_from") {
		t.Fatal("the upgrade did not create generated_from")
	}
	if n := countRows(t, db, "files"); n != 1 {
		t.Fatalf("the upgrade disturbed the existing files: %d rows, want 1", n)
	}
	// A header can be recorded for a file written before the table existed.
	insertGenerated(t, db, 1, 0, "api/v1/user.proto")
	if again, err := Migrate(ctx, db.DB, fixedClock()); err != nil || len(again) != 0 {
		t.Fatalf("re-running Migrate applied %v (%v); want nothing", again, err)
	}

	// Down: the v2 build opens the v3 index.
	onlyMigrations(t, 2)
	var newer *ErrSchemaNewer
	if _, err := Migrate(ctx, db.DB, fixedClock()); !errors.As(err, &newer) {
		t.Fatalf("the v2 build migrating a v3 index = %v, want ErrSchemaNewer", err)
	}
	if err := CheckVersion(ctx, db.DB); !errors.As(err, &newer) {
		t.Fatalf("the v2 build reading a v3 index = %v, want ErrSchemaNewer", err)
	}
	if v, _ := SchemaVersion(ctx, db.DB); v != latest {
		t.Fatalf("the refusal changed the schema version to %d", v)
	}
	if n := countRows(t, db, "generated_from"); n != 1 {
		t.Fatalf("the refusal touched generated_from: %d rows, want 1", n)
	}
}

// TestGeneratedFromGoesWithItsFile: an incremental update deletes and
// re-inserts a file's row, and publishing a rebuild deletes the previous run,
// so a header row must go with its file on both paths; and the table refuses
// what its CHECKs say it must.
func TestGeneratedFromGoesWithItsFile(t *testing.T) {
	ctx := context.Background()
	db, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedRunFileSymbols(t, db.DB)
	for name, stmt := range map[string]string{
		"a missing file":  `INSERT INTO generated_from(index_run_id, file_id, ordinal, marker_line) VALUES(1, 99, 0, 1)`,
		"marker line 0":   `INSERT INTO generated_from(index_run_id, file_id, ordinal, marker_line) VALUES(1, 1, 0, 0)`,
		"a negative rank": `INSERT INTO generated_from(index_run_id, file_id, ordinal, marker_line) VALUES(1, 1, -1, 1)`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	insertGenerated(t, db, 1, 0, "a.proto")
	insertGenerated(t, db, 1, 1, "b.proto")

	if _, err := db.ExecContext(ctx, `DELETE FROM files WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db, "generated_from"); n != 0 {
		t.Fatalf("deleting the file left %d rows, want 0", n)
	}

	seedRunFileSymbols2(t, db)
	insertGenerated(t, db, 2, 0, "c.proto")
	if _, err := db.ExecContext(ctx, `DELETE FROM index_runs WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db, "generated_from"); n != 0 {
		t.Fatalf("deleting the run left %d rows, want 0", n)
	}
}
