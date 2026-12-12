package store

import (
	"context"
	"strings"
	"testing"
)

// TestSymbolsFoldIndexMigration: 0048 adds the covering index the fuzzy
// lookup reads a run's folded names through, its down step drops it and
// loses nothing, and the fuzzy candidate read plans on it without touching
// the table.
func TestSymbolsFoldIndexMigration(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: t.TempDir() + "/index.db"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	step := migrationVersion(t, "symbols_fold_index")
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	onlyMigrations(t, step-1)
	if _, err := Migrate(ctx, db.Writer(), fixedClock()); err != nil {
		t.Fatal(err)
	}
	hasIndex := func() bool {
		var n int
		if err := db.Writer().QueryRowContext(ctx,
			`SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_symbols_fold'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	if hasIndex() {
		t.Fatal("idx_symbols_fold exists before 0048")
	}

	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	if _, err := Migrate(ctx, db.Writer(), fixedClock()); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if !hasIndex() {
		t.Fatal("0048 did not create idx_symbols_fold")
	}
	rows, err := db.Writer().QueryContext(ctx, `EXPLAIN QUERY PLAN SELECT DISTINCT s.name, s.name_fold FROM symbols s
	           WHERE s.index_run_id = ? AND s.kind <> 'file'`, 1)
	if err != nil {
		t.Fatal(err)
	}
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	_ = rows.Close()
	if p := strings.Join(plan, "\n"); !strings.Contains(p, "COVERING INDEX idx_symbols_fold") {
		t.Errorf("the fuzzy candidate read does not plan on the covering index:\n%s", p)
	}

	if losses, err := DownLosses(ctx, db.Writer(), step-1); err != nil || len(losses) != 0 {
		t.Errorf("DownLosses over 0048 = %v, %v; want none: an index holds no data", losses, err)
	}
	if _, err := MigrateDown(ctx, db.Writer(), step-1); err != nil {
		t.Fatalf("down: %v", err)
	}
	if hasIndex() {
		t.Error("idx_symbols_fold survived the down step")
	}
}
