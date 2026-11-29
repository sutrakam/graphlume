package store

import (
	"context"
	"errors"
	"testing"
)

// TestMigration0006UpDown verifies v5 -> v6 adds the dependency summaries,
// marks every published run (and only those) for a full sum so the policy
// rules read the edges until the next refresh, and that a v5 build refuses
// the upgraded index.
func TestMigration0006UpDown(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	onlyMigrations(t, 5)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	if v, _ := SchemaVersion(ctx, db.DB); v != 5 {
		t.Fatalf("v5 build wrote schema v%d", v)
	}
	if tableExists(t, db, "dep_dir_edges") {
		t.Fatal("the v5 schema already has dep_dir_edges")
	}
	for _, s := range []string{
		`INSERT INTO index_runs(id, status, committed, started_unix) VALUES(1, 'ready', 1, 0)`,
		`INSERT INTO index_runs(id, status, started_unix) VALUES(2, 'indexing', 0)`,
	} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatal(err)
		}
	}

	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	latest, err := LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	if latest < 6 {
		t.Fatalf("this build ships schema v%d; the dependency summaries are v6", latest)
	}
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil {
		t.Fatalf("upgrade to v6: %v", err)
	}
	if len(applied) == 0 || applied[0] != 6 {
		t.Fatalf("applied %v, want v6 first", applied)
	}
	for _, table := range []string{"dep_file_dirs", "dep_dir_edges", "dep_symbol_fanout"} {
		if !tableExists(t, db, table) {
			t.Fatalf("the upgrade did not create %s", table)
		}
	}

	rows, err := db.QueryContext(ctx, `SELECT index_run_id, file_id FROM file_rollup_dirty ORDER BY 1, 2`)
	if err != nil {
		t.Fatal(err)
	}
	var marks [][2]int64
	for rows.Next() {
		var m [2]int64
		if err := rows.Scan(&m[0], &m[1]); err != nil {
			t.Fatal(err)
		}
		marks = append(marks, m)
	}
	_ = rows.Close()
	if len(marks) != 1 || marks[0] != [2]int64{1, 0} {
		t.Fatalf("file_rollup_dirty after the upgrade: %v; want the whole-run mark on the published run only", marks)
	}

	for _, bad := range []string{
		`INSERT INTO dep_dir_edges (index_run_id, src_dir, dst_dir, rank_all, rank_nontest) VALUES (1, 'a', 'a', 3, 3)`,
		`INSERT INTO dep_dir_edges (index_run_id, src_dir, dst_dir, rank_all, rank_nontest) VALUES (1, 'a', 'b', 0, 0)`,
		`INSERT INTO dep_file_dirs (file_id, index_run_id, dir, is_test) VALUES (7, 1, 'a', 2)`,
	} {
		if _, err := db.ExecContext(ctx, bad); err == nil {
			t.Errorf("accepted a row the schema must refuse: %s", bad)
		}
	}
	if again, err := Migrate(ctx, db.DB, fixedClock()); err != nil || len(again) != 0 {
		t.Fatalf("re-running Migrate applied %v (%v); want nothing", again, err)
	}

	onlyMigrations(t, 5)
	var newer *ErrSchemaNewer
	if _, err := Migrate(ctx, db.DB, fixedClock()); !errors.As(err, &newer) {
		t.Fatalf("v5 migrating v6 index = %v, want ErrSchemaNewer", err)
	}
	if err := CheckVersion(ctx, db.DB); !errors.As(err, &newer) {
		t.Fatalf("v5 reading v6 index = %v, want ErrSchemaNewer", err)
	}
}
