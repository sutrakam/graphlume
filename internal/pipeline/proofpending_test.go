package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/proofcache"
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

// TestProofPendingCachesSidecars: the sidecars are decoded once and reused
// while unchanged on disk; a rewritten one is decoded again.
func TestProofPendingCachesSidecars(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, _ := repoWith(t, map[string]string{"a.ts": "function hello() {\n}\n"})
	dir, err := CompilerCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, slugOf(indexer.Project{Language: "typescript", Dir: "."})+".key")
	writeSidecarFile(t, keyPath, cacheSidecar{Key: "k", Language: "typescript", Dir: ".", Files: map[string]string{"a.ts": "v0"}})
	before := proofcache.Decodes()
	for range 3 {
		if got, err := ProofPending(ctx, reg, runID, root, []string{"a.ts"}); err != nil || len(got) != 1 {
			t.Fatalf("got %v, %v", got, err)
		}
	}
	if n := proofcache.Decodes() - before; n != 1 {
		t.Fatalf("sidecar decoded %d times over three answers, want 1", n)
	}
	writeSidecarFile(t, keyPath, cacheSidecar{Key: "k2", Language: "typescript", Dir: ".", Files: map[string]string{"a.ts": "v1"}})
	if got, err := ProofPending(ctx, reg, runID, root, []string{"a.ts"}); err != nil || len(got) != 0 {
		t.Fatalf("rewritten sidecar not read again: %v, %v", got, err)
	}
}

// TestProofPendingCacheDirWithGlobCharacters: the cache directory is a path,
// not a pattern, so brackets in it (from the cache base or the override) do
// not hide its sidecars.
func TestProofPendingCacheDirWithGlobCharacters(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, _ := repoWith(t, map[string]string{"a.ts": "function hello() {\n}\n"})
	for _, name := range []string{"cache [1]", "cache [x"} {
		dir := filepath.Join(t.TempDir(), name)
		t.Setenv(proofcache.Env, dir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		keyPath := filepath.Join(dir, slugOf(indexer.Project{Language: "typescript", Dir: "."})+".key")
		writeSidecarFile(t, keyPath, cacheSidecar{Key: "k", Language: "typescript", Dir: ".", Files: map[string]string{"a.ts": "v0"}})
		got, err := ProofPending(ctx, reg, runID, root, []string{"a.ts"})
		if err != nil || !slices.Equal(got, []string{"a.ts"}) {
			t.Fatalf("%q: outdated proof not marked: %v, %v", name, got, err)
		}
	}
}
