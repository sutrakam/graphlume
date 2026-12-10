package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

func TestProofPendingMarkedAndCleared(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, _ := repoWith(t, map[string]string{"a.ts": "function hello() {\n}\n"})
	dir, err := CompilerCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	proj := indexer.Project{Language: "typescript", Dir: "."}
	keyPath := filepath.Join(dir, slugOf(proj)+".key")
	paths := []string{"a.ts", "missing.ts"}

	got, err := ProofPending(ctx, reg, runID, root, paths)
	if err != nil || len(got) != 0 {
		t.Fatalf("no cached index: %v, %v", got, err)
	}

	// The index was built from an earlier text of a.ts (the run holds v1).
	writeSidecarFile(t, keyPath, cacheSidecar{Key: "k", Language: "typescript", Dir: ".", Files: map[string]string{"a.ts": "v0"}})
	got, err = ProofPending(ctx, reg, runID, root, paths)
	if err != nil || !slices.Equal(got, []string{"a.ts"}) {
		t.Fatalf("outdated proof not marked: %v, %v", got, err)
	}

	// `resolve` wrote a new index: the mark is gone with no other step.
	writeSidecarFile(t, keyPath, cacheSidecar{Key: "k2", Language: "typescript", Dir: ".", Files: map[string]string{"a.ts": "v1"}})
	got, err = ProofPending(ctx, reg, runID, root, paths)
	if err != nil || len(got) != 0 {
		t.Fatalf("mark not cleared: %v, %v", got, err)
	}
}
