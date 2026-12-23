package store

import (
	"context"
	"errors"
	"testing"
)

// TestMigration0005UpDown verifies v4 -> v5 upgrade adds the invariants table
// and indexes without disturbing existing index_runs/files, and v4 refuses v5.
func TestMigration0005UpDown(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	onlyMigrations(t, 4)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	if v, _ := SchemaVersion(ctx, db.DB); v != 4 {
		t.Fatalf("v4 build wrote schema v%d", v)
	}
	if tableExists(t, db, "invariants") {
		t.Fatal("the v4 schema already has invariants")
	}
	seedRunFileSymbols(t, db.DB)

	// Up: current build.
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	latest, err := LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	if latest < 5 {
		t.Fatalf("this build ships schema v%d; invariants is v5", latest)
	}
	var outdated *ErrSchemaOutdated
	if err := CheckVersion(ctx, db.DB); !errors.As(err, &outdated) {
		t.Fatalf("CheckVersion on v4 index = %v, want ErrSchemaOutdated", err)
	}
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil {
		t.Fatalf("upgrade to v5: %v", err)
	}
	if len(applied) == 0 || applied[0] != 5 {
		t.Fatalf("applied %v, want v5 first", applied)
	}
	if !tableExists(t, db, "invariants") {
		t.Fatal("the upgrade did not create invariants")
	}
	if n := countRows(t, db, "files"); n != 1 {
		t.Fatalf("the upgrade disturbed existing files: %d rows, want 1", n)
	}

	// Verify human-gated approval CHECK constraint: approved without approved_by must fail.
	if _, err := db.ExecContext(ctx, `
		INSERT INTO invariants(id, target_kind, target_key, title, body, severity, status, proposed_by, created_at, updated_at)
		VALUES('inv_bad', 'file', 'a.go', 't', 'b', 'warn', 'approved', 'agent:claude', 1, 1)`); err == nil {
		t.Fatal("approved invariant without approved_by succeeded, want CHECK constraint error")
	}

	// Valid approved invariant succeeds.
	if _, err := db.ExecContext(ctx, `
		INSERT INTO invariants(id, target_kind, target_key, title, body, severity, status, proposed_by, approved_by, created_at, updated_at, approved_at)
		VALUES('inv_ok', 'symbol', 'a.go::Fn', 'Keep pure', 'No I/O here.', 'block', 'approved', 'human:satya', 'human:satya', 1, 1, 1)`); err != nil {
		t.Fatalf("insert valid invariant: %v", err)
	}
	if again, err := Migrate(ctx, db.DB, fixedClock()); err != nil || len(again) != 0 {
		t.Fatalf("re-running Migrate applied %v (%v); want nothing", again, err)
	}

	// Down: v4 build opens v5 index.
	onlyMigrations(t, 4)
	var newer *ErrSchemaNewer
	if _, err := Migrate(ctx, db.DB, fixedClock()); !errors.As(err, &newer) {
		t.Fatalf("v4 migrating v5 index = %v, want ErrSchemaNewer", err)
	}
	if err := CheckVersion(ctx, db.DB); !errors.As(err, &newer) {
		t.Fatalf("v4 reading v5 index = %v, want ErrSchemaNewer", err)
	}
	if v, _ := SchemaVersion(ctx, db.DB); v != latest {
		t.Fatalf("refusal changed schema version to %d", v)
	}
	if n := countRows(t, db, "invariants"); n != 1 {
		t.Fatalf("refusal touched invariants: %d rows, want 1", n)
	}
}
