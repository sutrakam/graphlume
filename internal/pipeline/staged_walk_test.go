package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	acqfs "github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/indexer"
)

// The files a compiler pass stages in the tree are not the repository's: a
// watcher that updates while the pass runs must not index them. A file the
// user wrote at such a path is still theirs.
func TestWalkLeavesOutStagedFiles(t *testing.T) {
	t.Setenv("GRAPHLUME_SCIP_CACHE_DIR", t.TempDir())
	root := t.TempDir()
	for _, n := range []string{"App", "Edited"} {
		if err := os.WriteFile(filepath.Join(root, n+".vue"), []byte("<script lang=\"ts\">\nexport default {}\n</script>\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := CompilerCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	staged := stageVueMirrors(root, []indexer.Project{{Language: indexer.LangTypeScript, Dir: "."}})
	if len(staged) != 2 {
		t.Fatalf("staged %v, want two mirrors", staged)
	}
	ledger := func() {
		t.Helper()
		if err := writeStagingLedger(dir, staged, nil); err != nil {
			t.Fatal(err)
		}
	}
	ledger()
	if err := os.WriteFile(filepath.Join(root, "Edited.vue.ts"), []byte("export const mine = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := []string{"App.vue", "Edited.vue", "Edited.vue.ts"}

	for name, opts := range map[string][]acqfs.Option{"hashed": nil, "deferred hash": {acqfs.WithDeferredHash()}} {
		w, err := acqfs.NewWalker(root, config.Defaults(), opts...)
		if err != nil {
			t.Fatal(err)
		}
		found, err := w.Walk(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var got, streamed []string
		for _, d := range found {
			got = append(got, d.Path)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: Walk found %v, want %v", name, got, want)
		}
		if err := w.WalkStream(context.Background(), func(d acqfs.Discovered) error {
			streamed = append(streamed, d.Path)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		slices.Sort(streamed)
		if !slices.Equal(streamed, want) {
			t.Errorf("%s: WalkStream found %v, want %v", name, streamed, want)
		}
	}
}
