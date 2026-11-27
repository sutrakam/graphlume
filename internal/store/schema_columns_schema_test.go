package store

import (
	"context"
	"errors"
	"testing"
)

func insertSchemaColumn(t *testing.T, db *DB, fileID int64, column, confidence string) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), `
		INSERT INTO schema_columns(index_run_id, file_id, table_name, column_name, origin, operation, confidence, caveat, start_line)
		SELECT index_run_id, id, 'users', ?, 'migration', 'add', ?, 'incremental_migrations_not_replayed', 3 FROM files WHERE id = ?`,
		column, confidence, fileID); err != nil {
		t.Fatalf("insert schema_columns for file %d: %v", fileID, err)
	}
}

// TestMigration0004UpDown: up, an index written by the v3 build gains
// schema_columns and keeps its run; down, the v3 build refuses the upgraded
// index and leaves it exactly as found.
func TestMigration0004UpDown(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	onlyMigrations(t, 3)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	if v, _ := SchemaVersion(ctx, db.DB); v != 3 {
		t.Fatalf("v3 build wrote schema v%d", v)
	}
	if tableExists(t, db, "schema_columns") {
		t.Fatal("the v3 schema already has schema_columns")
	}
	seedRunFileSymbols(t, db.DB)

	// Up: the current build.
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	latest, err := LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	if latest < 4 {
		t.Fatalf("this build ships schema v%d; schema_columns is v4", latest)
	}
	var outdated *ErrSchemaOutdated
	if err := CheckVersion(ctx, db.DB); !errors.As(err, &outdated) {
		t.Fatalf("CheckVersion on the v3 index = %v, want ErrSchemaOutdated", err)
	}
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil {
		t.Fatalf("upgrade to v4: %v", err)
	}
	if len(applied) == 0 || applied[0] != 4 {
		t.Fatalf("applied %v, want v4 first", applied)
	}
	if !tableExists(t, db, "schema_columns") || !tableExists(t, db, "generated_from") {
		t.Fatal("the upgrade did not leave both schema_columns and generated_from")
	}
	if n := countRows(t, db, "files"); n != 1 {
		t.Fatalf("the upgrade disturbed the existing files: %d rows, want 1", n)
	}
	// A column can be recorded for a file written before the table existed.
	insertSchemaColumn(t, db, 1, "email", "medium")
	if again, err := Migrate(ctx, db.DB, fixedClock()); err != nil || len(again) != 0 {
		t.Fatalf("re-running Migrate applied %v (%v); want nothing", again, err)
	}

	// Down: the v3 build opens the v4 index.
	onlyMigrations(t, 3)
	var newer *ErrSchemaNewer
	if _, err := Migrate(ctx, db.DB, fixedClock()); !errors.As(err, &newer) {
		t.Fatalf("the v3 build migrating a v4 index = %v, want ErrSchemaNewer", err)
	}
	if err := CheckVersion(ctx, db.DB); !errors.As(err, &newer) {
		t.Fatalf("the v3 build reading a v4 index = %v, want ErrSchemaNewer", err)
	}
	if v, _ := SchemaVersion(ctx, db.DB); v != latest {
		t.Fatalf("the refusal changed the schema version to %d", v)
	}
	if n := countRows(t, db, "schema_columns"); n != 1 {
		t.Fatalf("the refusal touched schema_columns: %d rows, want 1", n)
	}
}

// TestSchemaColumnsGoWithTheirFile: an incremental update deletes and
// re-inserts a file's row, and publishing a rebuild deletes the previous run,
// so a column fact must go with its file on both paths; and the table refuses
// what its CHECKs say it must, exact above all.
func TestSchemaColumnsGoWithTheirFile(t *testing.T) {
	ctx := context.Background()
	db, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedRunFileSymbols(t, db.DB)
	const cols = `index_run_id, file_id, table_name, column_name, origin, operation, confidence`
	for name, stmt := range map[string]string{
		"a missing file":   `INSERT INTO schema_columns(` + cols + `) VALUES(1, 99, 'users', 'email', 'snapshot', 'declare', 'high')`,
		"exact confidence": `INSERT INTO schema_columns(` + cols + `) VALUES(1, 1, 'users', 'email', 'prisma', 'declare', 'exact')`,
		"an empty column":  `INSERT INTO schema_columns(` + cols + `) VALUES(1, 1, 'users', '', 'snapshot', 'declare', 'high')`,
		"an empty table":   `INSERT INTO schema_columns(` + cols + `) VALUES(1, 1, '', 'email', 'snapshot', 'declare', 'high')`,
		"an unknown op":    `INSERT INTO schema_columns(` + cols + `) VALUES(1, 1, 'users', 'email', 'snapshot', 'replay', 'high')`,
		"an unknown kind":  `INSERT INTO schema_columns(` + cols + `) VALUES(1, 1, 'users', 'email', 'guess', 'declare', 'high')`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	insertSchemaColumn(t, db, 1, "email", "medium")
	insertSchemaColumn(t, db, 1, "name", "low")

	if _, err := db.ExecContext(ctx, `DELETE FROM files WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db, "schema_columns"); n != 0 {
		t.Fatalf("deleting the file left %d rows, want 0", n)
	}

	seedRunFileSymbols2(t, db)
	insertSchemaColumn(t, db, 2, "email", "medium")
	if _, err := db.ExecContext(ctx, `DELETE FROM index_runs WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db, "schema_columns"); n != 0 {
		t.Fatalf("deleting the run left %d rows, want 0", n)
	}
}
