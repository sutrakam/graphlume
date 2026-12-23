package store

import (
	"context"
	"testing"
)

// Migration 0007 (audit W-14): Markdown headings stored as 'package' by
// earlier versions become 'heading'; a real package is left alone, and the
// cached run figures are marked stale.
func TestMigration0007RelabelsMarkdownHeadings(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	onlyMigrations(t, 6)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'indexing', 0)`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1, 1, 'README.md', 'markdown', 'h1')`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(2, 1, 'a.go', 'go', 'h2')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source)
		 VALUES(1, 1, 1, 'package', 'Install', 'README.md#Install', 'high', 'source_code')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source)
		 VALUES(2, 1, 2, 'package', 'a', 'a', 'high', 'source_code')`,
		`INSERT INTO run_stats(index_run_id, valid) VALUES(1, 1)`,
	} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatalf("seed %.50q: %v", s, err)
		}
	}
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil || len(applied) == 0 || applied[0] != 7 {
		t.Fatalf("applied %v, %v; want v7 first", applied, err)
	}
	var md, gopkg string
	var valid int
	if err := db.QueryRowContext(ctx, `SELECT
		(SELECT kind FROM symbols WHERE id = 1), (SELECT kind FROM symbols WHERE id = 2),
		(SELECT valid FROM run_stats WHERE index_run_id = 1)`).Scan(&md, &gopkg, &valid); err != nil {
		t.Fatal(err)
	}
	if md != "heading" || gopkg != "package" || valid != 0 {
		t.Fatalf("README heading %q, Go package %q, run_stats.valid %d; want heading, package, 0", md, gopkg, valid)
	}
}
