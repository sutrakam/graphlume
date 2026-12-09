package cli

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// committedMutationSeq reads the committed run's mutation sequence.
func committedMutationSeq(t *testing.T, root string) int64 {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var seq int64
	if err := db.QueryRowContext(ctx, `SELECT mutation_seq FROM index_runs WHERE committed = 1`).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	return seq
}

// TestSCIPImportAndPullMoveTheMutationSequence: both commands write the
// committed run's edges in place. A running serve keeps a CSR snapshot and
// memoised hub limits keyed by the run's mutation_seq, so a write that does
// not move it leaves serve answering from the edges it loaded before.
func TestSCIPImportAndPullMoveTheMutationSequence(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"package.json": `{"name":"proj"}`,
		"a.ts":         "function hello() {\n}\n",
	})
	for _, c := range []string{"init", "index"} {
		if out, err := run(t, root, c); err != nil {
			t.Fatalf("%s: %v\n%s", c, err, out)
		}
	}
	art := ciArtifact(t, map[string]string{"a.ts": fileHash(t, root, "a.ts")})

	before := committedMutationSeq(t, root)
	if out, err := run(t, root, "scip", "import", filepath.Join(art, "typescript.scip")); err != nil {
		t.Fatalf("scip import: %v\n%s", err, out)
	}
	afterImport := committedMutationSeq(t, root)
	if afterImport <= before {
		t.Errorf("scip import left mutation_seq at %d (was %d)", afterImport, before)
	}

	if out, err := run(t, root, "scip", "pull", "--from", art); err != nil {
		t.Fatalf("scip pull: %v\n%s", err, out)
	}
	if afterPull := committedMutationSeq(t, root); afterPull <= afterImport {
		t.Errorf("scip pull left mutation_seq at %d (was %d)", afterPull, afterImport)
	}
}
