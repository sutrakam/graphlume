package store

import (
	"context"
	"testing"
)

// Migration 0009: the re-resolution debt lives in the index, beside the rows
// that create it, and goes when its run goes.
func TestMigration0009ResolveQueue(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	onlyMigrations(t, 8)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil || len(applied) == 0 || applied[0] != 9 {
		t.Fatalf("applied %v, %v; want v9 first", applied, err)
	}
	for _, s := range []string{
		`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'indexing', 0)`,
		`INSERT INTO resolve_queue(index_run_id, path, reason, names, enqueued_unix) VALUES(1, 'a.go', 'selected', '', 5)`,
		`INSERT INTO resolve_queue(index_run_id, path, reason, names, enqueued_unix) VALUES(1, 'a.go', 'changed', 'A', 5)`,
		`INSERT INTO resolve_owed(index_run_id, go_types, binders, go_mounts, route_mounts) VALUES(1, 1, 0, 0, 0)`,
	} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatalf("seed %.60q: %v", s, err)
		}
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO resolve_queue(index_run_id, path, reason) VALUES(1, 'b.go', 'whatever')`); err == nil {
		t.Error("an unknown reason was accepted")
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM index_runs WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var q, o int
	if err := db.QueryRowContext(ctx,
		`SELECT (SELECT count(*) FROM resolve_queue), (SELECT count(*) FROM resolve_owed)`).Scan(&q, &o); err != nil {
		t.Fatal(err)
	}
	if q != 0 || o != 0 {
		t.Errorf("after the run was deleted: %d queue rows, %d owed rows; want 0, 0", q, o)
	}
}
