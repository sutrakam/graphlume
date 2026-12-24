package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// checkIndexMigration is the test of a migration that only adds one index:
// the index is absent before the step and present after it, planQuery (with
// one bound run id) plans on it with wantInPlan in its plan, and the down
// step loses nothing and drops it.
func checkIndexMigration(t *testing.T, migration, index, planQuery, wantInPlan string) {
	t.Helper()
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: t.TempDir() + "/index.db"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	step := migrationVersion(t, migration)
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	onlyMigrations(t, step-1)
	if _, err := Migrate(ctx, db.Writer(), fixedClock()); err != nil {
		t.Fatal(err)
	}
	hasIndex := func() bool {
		var n int
		if err := db.Writer().QueryRowContext(ctx,
			`SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, index).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	if hasIndex() {
		t.Fatalf("%s exists before %s", index, migration)
	}

	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	if _, err := Migrate(ctx, db.Writer(), fixedClock()); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if !hasIndex() {
		t.Fatalf("%s did not create %s", migration, index)
	}
	rows, err := db.Writer().QueryContext(ctx, `EXPLAIN QUERY PLAN `+planQuery, 1)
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
	if p := strings.Join(plan, "\n"); !strings.Contains(p, wantInPlan) {
		t.Errorf("the read does not plan on %s:\n%s", wantInPlan, p)
	}

	if losses, err := lossesOf(ctx, db, step); err != nil || len(losses) != 0 {
		t.Errorf("DownLosses over %s = %v, %v; want none: an index holds no data", migration, losses, err)
	}
	if _, err := MigrateDown(ctx, db.Writer(), step-1); err != nil {
		t.Fatalf("down: %v", err)
	}
	if hasIndex() {
		t.Errorf("%s survived the down step", index)
	}
}

// lossesOf is what the down step of one migration says it loses: DownLosses
// back over it names the later migrations' losses too.
func lossesOf(ctx context.Context, db *DB, step int) ([]string, error) {
	all, err := DownLosses(ctx, db.Writer(), step-1)
	return slices.DeleteFunc(all, func(l string) bool { return !strings.HasPrefix(l, fmt.Sprintf("%04d_", step)) }), err
}
