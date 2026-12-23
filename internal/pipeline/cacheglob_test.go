package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// moveCacheToGlobDir moves the compiler cache of root to a directory whose
// name holds glob characters and points SCIPCacheEnv at it.
func moveCacheToGlobDir(t *testing.T, root, name string) {
	t.Helper()
	from, err := CompilerCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(t.TempDir(), name)
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	t.Setenv(SCIPCacheEnv, to)
}

// TestImportPulledCacheDirWithGlobCharacters: the pulled directory is a path,
// not a pattern, so brackets in it do not hide the pulled sidecars.
func TestImportPulledCacheDirWithGlobCharacters(t *testing.T) {
	for _, name := range []string{"cache [1]", "cache [x"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			root, reg, runID, _ := repoWith(t, map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n"})
			fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
			opts := CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake}
			if out := RunCompilerIndexers(ctx, reg, runID, opts); out.Err != nil {
				t.Fatal(out.Err)
			}
			pullFromCI(t, root)
			moveCacheToGlobDir(t, root, name)
			got, err := ImportPulled(ctx, reg, runID, root)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 {
				t.Fatalf("pulled %+v: want the one pulled index found", got)
			}
		})
	}
}

// TestRestoreCompilerProofCacheDirWithGlobCharacters: the cache directory is
// a path, not a pattern, so brackets in it do not hide the cached sidecars.
func TestRestoreCompilerProofCacheDirWithGlobCharacters(t *testing.T) {
	for _, name := range []string{"cache [1]", "cache [x"} {
		t.Run(name, func(t *testing.T) {
			h, _ := restoreRepo(t)
			moveCacheToGlobDir(t, h.root, name)
			h.write("src/other.rs", "// edited\npub fn target() {\n}\n")
			changes := h.replaceWithoutRestore()
			r := RestoreCompilerProof(context.Background(), h.reg, h.runID, h.root, changes)
			if r.Err != nil || r.Restored != 1 {
				t.Fatalf("restore = %+v, want the one edge put back", r)
			}
		})
	}
}
