package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestPrefixIndexesMigration: 0055 drops the indexes that are the start of
// another and keeps only bound references in idx_refs_resolved_fk. On an
// index with rows, one a bulk load was interrupted in included, every read by
// the shorter key has an index still, deleting a symbol still unbinds its
// references, and the down step puts the four back and loses nothing.
func TestPrefixIndexesMigration(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	step := migrationVersion(t, "prefix_indexes")
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	onlyMigrations(t, step-1)
	if _, err := Migrate(ctx, db.Writer(), fixedClock()); err != nil {
		t.Fatal(err)
	}
	indexSQL := func(name string) string {
		t.Helper()
		var s string
		if err := db.Writer().QueryRowContext(ctx,
			`SELECT COALESCE((SELECT sql FROM sqlite_master WHERE type = 'index' AND name = ?), '')`, name).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	dropped := []string{"idx_symbols_fqn", "idx_symbols_file", "idx_imports_run"}
	const bound = "idx_refs_resolved_fk"
	for _, name := range append([]string{bound}, dropped...) {
		if s := indexSQL(name); s == "" || strings.Contains(s, "WHERE") {
			t.Fatalf("%s before the step: %q, want a full index", name, s)
		}
	}
	for _, q := range []string{
		`INSERT INTO index_runs(id, status, committed, started_unix) VALUES (1, 'ready', 1, 0)`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES (1, 1, 'a.go', 'go', 'h')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source) VALUES
		 (1, 1, 1, 'function', 'A', 'a.A', 'high', 'source_code'), (2, 1, 1, 'function', 'B', 'a.B', 'high', 'source_code')`,
		`INSERT INTO symbol_references(id, index_run_id, file_id, name, kind, start_line, resolution, resolved_symbol_id) VALUES
		 (1, 1, 1, 'A', 'reference.call', 3, 'resolved', 1), (2, 1, 1, 'Println', 'reference.call', 4, 'unresolved', NULL),
		 (3, 1, 1, 'B', 'reference.call', 5, 'resolved', 2)`,
		// A bulk load that set idx_symbols_fqn aside and was interrupted.
		`INSERT INTO deferred_schema(name, kind, sql) SELECT name, 'index', sql FROM sqlite_master WHERE name = 'idx_symbols_fqn'`,
		`DROP INDEX idx_symbols_fqn`,
	} {
		if _, err := db.Writer().ExecContext(ctx, q); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}

	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	if _, err := Migrate(ctx, db.Writer(), fixedClock()); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	for _, name := range dropped {
		if s := indexSQL(name); s != "" {
			t.Errorf("%s is still there: %s", name, s)
		}
	}
	if s := indexSQL(bound); !strings.Contains(s, "WHERE resolved_symbol_id IS NOT NULL") {
		t.Errorf("%s = %q, want a partial index", bound, s)
	}
	var deferred int
	if err := db.Writer().QueryRowContext(ctx, `SELECT count(*) FROM deferred_schema`).Scan(&deferred); err != nil || deferred != 0 {
		t.Errorf("%d indexes are still to be restored (%v); restoring one would bring it back", deferred, err)
	}
	for q, want := range map[string]string{
		`SELECT id FROM symbols WHERE index_run_id = ? AND fqn = 'a.A'`:                                           "sqlite_autoindex_symbols_1 (index_run_id=? AND fqn=?)",
		`SELECT kind FROM symbols WHERE file_id = ?`:                                                              "idx_symbols_file_name (file_id=?)",
		`SELECT path FROM file_imports WHERE index_run_id = ?`:                                                    "idx_imports_path (index_run_id=?)",
		`SELECT id FROM symbol_references WHERE resolved_symbol_id = ?`:                                           "idx_refs_resolved_fk (resolved_symbol_id=?)",
		`SELECT id FROM symbol_references WHERE resolved_symbol_id IN (?, 7)`:                                     "idx_refs_resolved_fk (resolved_symbol_id=?)",
		`SELECT r.id FROM symbols s CROSS JOIN symbol_references r ON r.resolved_symbol_id = s.id WHERE s.id = ?`: "idx_refs_resolved_fk (resolved_symbol_id=?)",
		`UPDATE symbol_references SET resolved_symbol_id = NULL WHERE resolved_symbol_id = ?`:                     "idx_refs_resolved_fk (resolved_symbol_id=?)",
	} {
		plan, err := explain(ctx, db, q)
		if err != nil || !strings.Contains(strings.Join(plan, "\n"), want) {
			t.Errorf("%s\nplans %q, %v; want %s", q, plan, err, want)
		}
	}
	if _, err := db.Writer().ExecContext(ctx, `DELETE FROM symbols WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var unbound int
	if err := db.Writer().QueryRowContext(ctx, `SELECT count(*) FROM symbol_references WHERE resolved_symbol_id IS NULL`).Scan(&unbound); err != nil || unbound != 2 {
		t.Errorf("%d references are bound to nothing after their symbol went, %v; want 2", unbound, err)
	}
	var check string
	if err := db.Writer().QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&check); err != nil || check != "ok" {
		t.Errorf("integrity_check = %q, %v", check, err)
	}

	if losses, err := lossesOf(ctx, db, step); err != nil || len(losses) != 0 {
		t.Errorf("DownLosses = %v, %v; want none: an index holds no data", losses, err)
	}
	if _, err := MigrateDown(ctx, db.Writer(), step-1); err != nil {
		t.Fatalf("down: %v", err)
	}
	for _, name := range append([]string{bound}, dropped...) {
		if s := indexSQL(name); s == "" || strings.Contains(s, "WHERE") {
			t.Errorf("%s after the down step: %q, want the full index back", name, s)
		}
	}
}
