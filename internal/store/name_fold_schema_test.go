package store

import (
	"context"
	"testing"
)

// TestNameFoldMigration: migrating an index that already holds symbols adds
// name_fold and folds every existing name (NFC plus case fold), so a name
// indexed before the column existed matches like one indexed after.
func TestNameFoldMigration(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	onlyMigrations(t, 24)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'ready', 0)`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1, 1, 'a.go', 'go', 'h')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source) VALUES(1,1,1,'type','Straße','a.Straße','high','tree-sitter')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source) VALUES(2,1,1,'type','İstanbul','a.İstanbul','high','tree-sitter')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source) VALUES(3,1,1,'type','ΟΔΟΣ','a.ΟΔΟΣ','high','tree-sitter')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil || len(applied) == 0 || applied[0] != 25 {
		t.Fatalf("applied %v, %v; want v25 first", applied, err)
	}
	for id, want := range map[int]string{1: "strasse", 2: "istanbul", 3: "οδοσ"} {
		var got string
		if err := db.QueryRowContext(ctx, `SELECT name_fold FROM symbols WHERE id = ?`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("symbol %d name_fold = %q, want %q", id, got, want)
		}
	}
}
