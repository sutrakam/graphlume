package store

import (
	"context"
	"strings"
	"testing"
)

// TestStableKeyIsUniquePerRun: a stable key names one symbol in a run, not
// only in a file, so an in-place update can find a row by (run, key). Rows a
// resolver derives have no key, and any number of them may share NULL. The
// per-file index 0014 created is gone: the key starts with the path, so it
// held the same set of keys.
func TestStableKeyIsUniquePerRun(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}

	idx := indexNames(t, db, "symbols")
	if _, ok := idx["idx_symbols_stable_key"]; ok {
		t.Error("the per-file stable key index survived")
	}
	s := idx["idx_symbols_run_stable_key"]
	if !strings.Contains(s, "UNIQUE") || !strings.Contains(s, "(index_run_id, stable_key)") ||
		!strings.Contains(s, "WHERE stable_key IS NOT NULL") {
		t.Fatalf("idx_symbols_run_stable_key = %q, want a partial unique index on (index_run_id, stable_key)", s)
	}

	for _, q := range []string{
		`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'indexing', 0)`,
		`INSERT INTO index_runs(id, status, started_unix) VALUES(2, 'indexing', 0)`,
		`INSERT INTO files(id, index_run_id, path, content_hash) VALUES(1, 1, 'a.go', 'h1')`,
		`INSERT INTO files(id, index_run_id, path, content_hash) VALUES(2, 1, 'b.go', 'h2')`,
		`INSERT INTO files(id, index_run_id, path, content_hash) VALUES(3, 2, 'a.go', 'h1')`,
		`INSERT INTO symbols(index_run_id, file_id, kind, name, fqn, confidence, source, stable_key)
		 VALUES(1, 1, 'function', 'A', 'pkg.A', 'high', 'source_code', 'k')`,
		// The same key in another run.
		`INSERT INTO symbols(index_run_id, file_id, kind, name, fqn, confidence, source, stable_key)
		 VALUES(2, 3, 'function', 'A', 'pkg.A', 'high', 'source_code', 'k')`,
		// Two derived rows without a key.
		`INSERT INTO symbols(index_run_id, file_id, kind, name, fqn, confidence, source)
		 VALUES(1, 1, 'file', 'a.go', 'a.go', 'high', 'source_code')`,
		`INSERT INTO symbols(index_run_id, file_id, kind, name, fqn, confidence, source)
		 VALUES(1, 2, 'file', 'b.go', 'b.go', 'high', 'source_code')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%.60q: %v", q, err)
		}
	}
	// The same key in another file of the same run.
	if _, err := db.ExecContext(ctx, `INSERT INTO symbols(index_run_id, file_id, kind, name, fqn, confidence, source, stable_key)
		 VALUES(1, 2, 'function', 'A', 'pkg.A', 'high', 'source_code', 'k')`); err == nil {
		t.Error("two symbols of one run took the same stable_key")
	}
}
