package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"
)

// TestMigrateDownRoundTrip: stepping back to the version before the newest
// migration drops what it made, and migrating again restores it.
func TestMigrateDownRoundTrip(t *testing.T) {
	ctx := context.Background()
	db, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	latest, _ := LatestVersion()
	for _, tb := range []string{"graph_change_log", "llm_notes"} {
		if !tableExists(t, db, tb) {
			t.Fatalf("%s missing before the down step", tb)
		}
	}
	// Two steps back: the newest migration (llm_notes), then the one before
	// it (graph_change_log).
	reverted, err := MigrateDown(ctx, db.DB, latest-2)
	if err != nil {
		t.Fatalf("MigrateDown: %v", err)
	}
	if len(reverted) != 2 || reverted[0] != latest || reverted[1] != latest-1 {
		t.Fatalf("reverted %v, want [%d %d]", reverted, latest, latest-1)
	}
	if v, _ := SchemaVersion(ctx, db.DB); v != latest-2 {
		t.Fatalf("version after down = %d, want %d", v, latest-2)
	}
	for _, tb := range []string{"graph_change_log", "llm_notes"} {
		if tableExists(t, db, tb) {
			t.Fatalf("down step left %s behind", tb)
		}
	}
	if applied, err := Migrate(ctx, db.DB, fixedClock()); err != nil || len(applied) != 2 {
		t.Fatalf("re-migrate applied %v (%v), want two", applied, err)
	}
	for _, tb := range []string{"graph_change_log", "llm_notes"} {
		if !tableExists(t, db, tb) {
			t.Fatalf("re-migrate did not restore %s", tb)
		}
	}
}

// TestMigrateDownRefusesWithoutDownStep: a path that crosses a migration with
// no down step changes nothing.
func TestMigrateDownRefusesWithoutDownStep(t *testing.T) {
	ctx := context.Background()
	restore := WithMigrationsForTesting(fstest.MapFS{
		"0001_a.sql":      {Data: []byte("CREATE TABLE a(x);")},
		"0002_b.sql":      {Data: []byte("CREATE TABLE b(x);")},
		"0002_b.down.sql": {Data: []byte("DROP TABLE b;")},
		"0003_c.sql":      {Data: []byte("CREATE TABLE c(x);")},
	})
	defer restore()
	db, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateDown(ctx, db.DB, 1); err == nil || !strings.Contains(err.Error(), "0003_c") {
		t.Fatalf("down across 0003 = %v, want an error naming 0003_c", err)
	}
	if v, _ := SchemaVersion(ctx, db.DB); v != 3 {
		t.Fatalf("a refused down step moved the version to %d", v)
	}
	if got, err := MigrateDown(ctx, db.DB, 3); err != nil || len(got) != 0 {
		t.Fatalf("down to the current version = %v, %v; want nothing", got, err)
	}
}

// TestOldBinaryRefusesNewSchema: a build that knows fewer migrations will not
// migrate, read, or step down an index a newer build wrote.
func TestOldBinaryRefusesNewSchema(t *testing.T) {
	ctx := context.Background()
	db, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	latest, _ := LatestVersion()
	restore := WithMigrationsForTesting(fstest.MapFS{"0001_a.sql": {Data: []byte("SELECT 1;")}})
	defer restore()
	var newer *ErrSchemaNewer
	if _, err := Migrate(ctx, db.DB, fixedClock()); !errors.As(err, &newer) {
		t.Fatalf("Migrate = %v, want ErrSchemaNewer", err)
	}
	if err := CheckVersion(ctx, db.DB); !errors.As(err, &newer) {
		t.Fatalf("CheckVersion = %v, want ErrSchemaNewer", err)
	}
	if _, err := MigrateDown(ctx, db.DB, 0); !errors.As(err, &newer) {
		t.Fatalf("MigrateDown = %v, want ErrSchemaNewer", err)
	}
	if v, _ := SchemaVersion(ctx, db.DB); v != latest {
		t.Fatalf("refusals moved the version to %d", v)
	}
}
