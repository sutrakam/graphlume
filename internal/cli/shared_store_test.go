package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/sharedstore"
)

// sharedStoreRepo is a committed repository with one Go file.
func sharedStoreRepo(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	gitRun(t, root, "init", "-q", "-b", "main")
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc main() { helper() }\n\nfunc helper() {}\n"})
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "-c", "commit.gpgsign=false", "commit", "-q", "--no-verify", "-m", "c")
	return root
}

// committedIndexes lists the committed indexes under home's stores.
func committedIndexes(t *testing.T, home string) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(home, ".graphlume", "stores", "*", "commits", "*", IndexFile))
	return m
}

// init --index publishes the index of a clean checkout to the shared store,
// and a second checkout of the same repository starts from it.
func TestInitSeedsSecondCheckoutFromSharedStore(t *testing.T) {
	home := isolateHome(t)
	t.Setenv(sharedstore.EnvShared, "")
	root := sharedStoreRepo(t)
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if _, ok := sharedstore.ReadPointer(root); !ok {
		t.Fatal("init wrote no .graphlume/store.json")
	}
	if got := committedIndexes(t, home); len(got) != 1 {
		t.Fatalf("committed indexes %v, want 1", got)
	}

	second := filepath.Join(t.TempDir(), "second")
	gitRun(t, root, "worktree", "add", "-q", "--detach", second)
	out, err := run(t, second, "init", "--index")
	if err != nil {
		t.Fatalf("init in the second checkout: %v\n%s", err, out)
	}
	p, ok := sharedstore.ReadPointer(second)
	if !ok || p.SeededFrom == "" {
		t.Fatalf("the second checkout was not seeded: %+v\n%s", p, out)
	}
	if out, err := run(t, second, "callers", "helper"); err != nil || !strings.Contains(out, "main") {
		t.Fatalf("the seeded index does not answer: %v\n%s", err, out)
	}

	// Cleaning one checkout keeps the store the others start from.
	if out, err := run(t, second, "clean", "--yes"); err != nil || !strings.Contains(out, "shared index store") {
		t.Fatalf("clean: %v\n%s", err, out)
	}
	if got := committedIndexes(t, home); len(got) != 1 {
		t.Fatalf("clean of one checkout removed the shared store: %v", got)
	}
}

// storage.shared: false, or GRAPHLUME_SHARED_STORE=off, leaves the layout as
// it was before the shared store: no store.json and no stores directory.
func TestSharedStoreOffKeepsTheLayout(t *testing.T) {
	for _, how := range []string{"env", "config"} {
		t.Run(how, func(t *testing.T) {
			home := isolateHome(t)
			root := sharedStoreRepo(t)
			if how == "env" {
				t.Setenv(sharedstore.EnvShared, "off")
			} else {
				t.Setenv(sharedstore.EnvShared, "")
				cfgDir := os.Getenv("GRAPHLUME_CONFIG_HOME")
				if err := os.WriteFile(filepath.Join(cfgDir, "config.yml"), []byte("storage:\n  shared: false\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if out, err := run(t, root, "init", "--index"); err != nil {
				t.Fatalf("init: %v\n%s", err, out)
			}
			if _, err := os.Stat(filepath.Join(root, IndexDir, sharedstore.PointerFile)); err == nil {
				t.Error("store.json written with the shared store off")
			}
			if _, err := os.Stat(filepath.Join(home, ".graphlume", "stores")); err == nil {
				t.Error("a stores directory was made with the shared store off")
			}
		})
	}
}

// An index pass keeps what it parsed in the shared store's parse cache, so a
// later pass over the same bytes (another checkout, a branch switch back)
// reads it instead of parsing.
func TestIndexFillsSharedParseCache(t *testing.T) {
	home := isolateHome(t)
	t.Setenv(sharedstore.EnvShared, "")
	root := sharedStoreRepo(t)
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	m, _ := filepath.Glob(filepath.Join(home, ".graphlume", "stores", "*", "parse", "*", "index.log"))
	if len(m) != 1 {
		t.Fatalf("parse cache indexes %v, want 1", m)
	}
}

// The parse cache is opened once per process for a project, not on every
// refresh: each open would compute the store key and read the cache's
// whole index again.
func TestParseCacheForIsOpenedOncePerProcess(t *testing.T) {
	isolateHome(t)
	t.Setenv(sharedstore.EnvShared, "")
	root := sharedStoreRepo(t)
	g := &Global{cfg: config.Config{RepoRoot: root}}
	first := parseCacheFor(g)
	if first == nil {
		t.Fatal("no parse cache for a committed repository with the store on")
	}
	again := parseCacheFor(&Global{cfg: config.Config{RepoRoot: root}})
	if again != first {
		t.Fatal("a second refresh opened the parse cache again")
	}
	t.Setenv(sharedstore.EnvShared, "off")
	if c := parseCacheFor(g); c != nil {
		t.Fatal("GRAPHLUME_SHARED_STORE=off still returns the parse cache")
	}
}
