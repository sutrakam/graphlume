package pipeline

import (
	"context"
	"errors"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestBackgroundImportSkipsFilesChangedWhileIndexing: the indexers run with
// no lock held; a file saved meanwhile is re-indexed by the incremental pass,
// and its compiler document describes text that is gone. BeforeImport is where
// the write lock is taken, and from there the changed file's document is
// skipped, never imported at stale lines.
func TestBackgroundImportSkipsFilesChangedWhileIndexing(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, db := repoWith(t, map[string]string{
		"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n",
	})
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	released := false
	opts := CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake,
		BeforeImport: func(context.Context) (int64, func(), error) {
			// A save landed while the indexer ran.
			if _, err := db.ExecContext(ctx, `UPDATE files SET content_hash = 'edited' WHERE path = 'a.ts'`); err != nil {
				t.Fatal(err)
			}
			return runID, func() { released = true }, nil
		}}
	out := RunCompilerIndexers(ctx, reg, runID, opts)
	if out.Err != nil {
		t.Fatal(out.Err)
	}
	if !released {
		t.Error("the lock BeforeImport took was not released")
	}
	if len(out.Changed) != 1 || out.Changed[0] != "a.ts" {
		t.Errorf("changed = %v, want [a.ts]", out.Changed)
	}
	if got := out.Steps[0].Import.Ingest.DocumentsSkipped; got != 1 {
		t.Errorf("documents skipped = %d, want 1", got)
	}
	if out.Steps[0].Import.SymbolsMatched != 0 {
		t.Errorf("a changed file's compiler facts were imported: %+v", out.Steps[0].Import)
	}
	var exact int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM edges_v WHERE confidence = ?`, string(model.ConfidenceExact)).Scan(&exact); err != nil {
		t.Fatal(err)
	}
	if exact != 0 {
		t.Errorf("%d exact edges from a skipped document", exact)
	}
}

// TestBackgroundImportOfAnUnchangedTreeImportsEverything: nothing saved
// while indexing, so the background path imports what the foreground does.
func TestBackgroundImportOfAnUnchangedTreeImportsEverything(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, _ := repoWith(t, map[string]string{
		"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n",
	})
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	out := RunCompilerIndexers(ctx, reg, runID, CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake,
		BeforeImport: func(context.Context) (int64, func(), error) { return runID, func() {}, nil }})
	if out.Err != nil {
		t.Fatal(out.Err)
	}
	if len(out.Changed) != 0 || out.Steps[0].Import.SymbolsMatched != 1 || out.ImportedInto != runID {
		t.Errorf("changed %v, import %+v, into %d", out.Changed, out.Steps[0].Import, out.ImportedInto)
	}
}

// TestBackgroundImportStopsWhenTheLockIsNotTaken: a BeforeImport that cannot
// take the write lock (another writer, a stop) writes nothing.
func TestBackgroundImportStopsWhenTheLockIsNotTaken(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, db := repoWith(t, map[string]string{
		"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n",
	})
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	busy := errors.New("another index is running")
	out := RunCompilerIndexers(ctx, reg, runID, CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake,
		BeforeImport: func(context.Context) (int64, func(), error) { return 0, nil, busy }})
	if !errors.Is(out.Err, busy) {
		t.Fatalf("err = %v, want the lock error", out.Err)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM edges_v WHERE source = 'compiler'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d compiler edges written without the lock", n)
	}
}

func TestChangedFilesTreatsNewFilesAsChanged(t *testing.T) {
	before := []model.File{{Path: "a", ContentHash: "1"}, {Path: "b", ContentHash: "1"}}
	now := []model.File{{Path: "a", ContentHash: "1"}, {Path: "b", ContentHash: "2"}, {Path: "c", ContentHash: "1"}}
	got := changedFiles(before, now)
	if !got["b"] || !got["c"] || got["a"] || len(got) != 2 {
		t.Errorf("changed = %v, want b (edited) and c (new)", got)
	}
}
