package cli

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// doctor --verify-index compares the dependency summaries with the edges:
// it passes a summed index, fails one holding a dependency no edge makes,
// and does not compare summaries no rule reads (the run marked for a sum).
func TestDoctorComparesTheDependencySummariesWithTheEdges(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if _, err := run(t, root, "init"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	withDB := func(f func(db *store.DB)) {
		t.Helper()
		db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
		if err != nil {
			t.Fatal(err)
		}
		f(db)
		_ = db.Close()
	}
	withDB(func(db *store.DB) {
		seed(t, db, ctx)
		// Summed as an index is when it finishes writing.
		if err := registry.New(db).RefreshFileRollup(ctx, 1); err != nil {
			t.Fatal(err)
		}
	})
	out, err := run(t, root, "doctor", "--verify-index")
	if err != nil {
		t.Fatalf("doctor failed on a summed index: %v\n%s", err, out)
	}
	if !strings.Contains(out, "stale dependency summaries") {
		t.Fatalf("doctor did not check the dependency summaries:\n%s", out)
	}

	withDB(func(db *store.DB) {
		if _, err := db.ExecContext(ctx, `INSERT INTO dep_dir_edges (index_run_id, src_dir, dst_dir, rank_all, rank_nontest)
			VALUES (1, 'nowhere', 'elsewhere', 3, 3)`); err != nil {
			t.Fatal(err)
		}
	})
	out, err = run(t, root, "doctor", "--verify-index")
	if err == nil {
		t.Fatalf("doctor passed summaries holding a dependency no edge makes:\n%s", out)
	}
	if !strings.Contains(out, "stale dependency summaries") || !strings.Contains(out, "FAIL") {
		t.Errorf("expected a stale-summaries FAIL, got:\n%s", out)
	}

	withDB(func(db *store.DB) {
		if err := registry.New(db).MarkFileRollupStale(ctx, 1); err != nil {
			t.Fatal(err)
		}
	})
	if out, err := run(t, root, "doctor", "--verify-index"); err != nil {
		t.Fatalf("doctor compared summaries no rule reads (the run is marked for a sum): %v\n%s", err, out)
	}
}
