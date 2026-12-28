package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/sharedstore"
	"github.com/sutrakam/graphlume/internal/store"
)

// commitAll commits everything in root.
func commitAll(t *testing.T, root, msg string) {
	t.Helper()
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "-c", "commit.gpgsign=false", "commit", "-q", "--no-verify", "-m", msg)
}

// busyCheckout is a repository whose main checkout is indexed and has edits
// it never committed, so the shared store holds no index of its newest
// commit: only its own live index is near HEAD.
func busyCheckout(t *testing.T) (home, root string) {
	t.Helper()
	home = isolateHome(t)
	t.Setenv(sharedstore.EnvShared, "")
	root = sharedStoreRepo(t)
	writeFiles(t, root, map[string]string{
		"late.go": "package main\n\nfunc Late() { helper() }\n",
		"swap.go": "package main\n\nfunc SwapA() { helper() }\n",
	})
	commitAll(t, root, "late")
	writeFiles(t, root, map[string]string{"draft.go": "package main\n\nfunc OnlyInMain() { helper() }\n"})
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if got := committedIndexes(t, home); len(got) != 0 {
		t.Fatalf("a checkout with uncommitted files published an index: %v", got)
	}
	return home, root
}

// seededCheckout is the checkout wt's store.json says its index came from.
func seededCheckout(t *testing.T, wt string) string {
	t.Helper()
	var p struct {
		SeededCheckout string `json:"seeded_checkout"`
	}
	data, err := os.ReadFile(filepath.Join(wt, IndexDir, sharedstore.PointerFile))
	if err != nil {
		return ""
	}
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	return p.SeededCheckout
}

func sameFolder(t *testing.T, a, b string) bool {
	t.Helper()
	ra, erra := filepath.EvalSymlinks(a)
	rb, errb := filepath.EvalSymlinks(b)
	return erra == nil && errb == nil && ra == rb
}

// A worktree of a repository whose main checkout is never clean starts from
// the main checkout's live index, and one update makes its answers a cold
// build's: nothing the main checkout has not committed is left in them, not
// even an edit whose file has the size and time of the worktree's own.
func TestWorktreeStartsFromTheMainCheckoutsLiveIndex(t *testing.T) {
	_, root := busyCheckout(t)
	when := time.Now().Add(-time.Hour).Truncate(time.Second)
	writeFiles(t, root, map[string]string{"swap.go": "package main\n\nfunc SwapB() { helper() }\n"})
	if err := os.Chtimes(filepath.Join(root, "swap.go"), when, when); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}

	wt := filepath.Join(t.TempDir(), "wt")
	gitRun(t, root, "worktree", "add", "-q", "-b", "feature", wt)
	writeFiles(t, wt, map[string]string{"extra.go": "package main\n\nfunc OnlyInWorktree() { helper() }\n"})
	commitAll(t, wt, "extra")
	if err := os.Chtimes(filepath.Join(wt, "swap.go"), when, when); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, wt, "auto-index"); err != nil {
		t.Fatalf("auto-index: %v\n%s", err, out)
	}
	if got := seededCheckout(t, wt); !sameFolder(t, got, root) {
		t.Fatalf("the worktree started from %q, want the live index of %s", got, root)
	}
	logData, _ := os.ReadFile(filepath.Join(wt, IndexDir, "logs", "auto-index.log"))
	if lt := string(logData); !strings.Contains(lt, "live index") || !strings.Contains(lt, "Updated ") || strings.Contains(lt, "Indexed ") {
		t.Fatalf("the worktree was not brought up from the live index with an update:\n%s", lt)
	}

	cold := filepath.Join(t.TempDir(), "cold")
	gitRun(t, root, "worktree", "add", "-q", "--detach", cold, "feature")
	t.Setenv(sharedstore.EnvShared, "off")
	if out, err := run(t, cold, "init", "--index"); err != nil {
		t.Fatalf("cold init: %v\n%s", err, out)
	}
	t.Setenv(sharedstore.EnvShared, "")
	for _, q := range [][]string{{"callers", "helper"}, {"symbol", "OnlyInWorktree"}, {"symbol", "OnlyInMain"}, {"symbol", "SwapA"}, {"symbol", "SwapB"}} {
		got, gerr := run(t, wt, q...)
		want, werr := run(t, cold, q...)
		got = strings.ReplaceAll(got, wt, "<root>")
		want = strings.ReplaceAll(want, cold, "<root>")
		if (gerr == nil) != (werr == nil) || got != want {
			t.Errorf("%v: seeded (%v)\n%s\ncold (%v)\n%s", q, gerr, got, werr, want)
		}
	}
	// The main checkout's own index is only read.
	if out, err := run(t, root, "symbol", "OnlyInMain"); err != nil || !strings.Contains(out, "draft.go") {
		t.Errorf("the main checkout lost its own edit: %v\n%s", err, out)
	}
}

// askRoot asks a server of self for a symbol with root set to wt.
func askRoot(t *testing.T, self, wt, name string) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g := testGlobal(t, self)
	opts := agentServerOptions{}
	rr, closeRoots := rootRouterFor(ctx, g, opts, false)
	defer closeRoots()
	opts.RootRouter = rr
	srv, stop, err := openAgentServer(ctx, g, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	inv, err := srv.NewInvoker(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inv.Close() }()
	args, _ := json.Marshal(map[string]string{"name": name, "root": wt})
	res, err := inv.Call(ctx, "symbol", args)
	if err != nil {
		t.Fatal(err)
	}
	return res.Text
}

// A call that names a worktree with no index as root is answered from an
// index started from the main checkout's live one, and git does not list
// that index as an untracked file.
func TestServeRootStartsAWorktreeFromTheLiveIndex(t *testing.T) {
	_, root := busyCheckout(t)
	wt := filepath.Join(t.TempDir(), "wt")
	gitRun(t, root, "worktree", "add", "-q", "-b", "feature", wt)
	if got := askRoot(t, root, wt, "Late"); !strings.Contains(got, "late.go") {
		t.Fatalf("the worktree was not answered:\n%s", got)
	}
	if got := seededCheckout(t, wt); !sameFolder(t, got, root) {
		t.Errorf("the worktree started from %q, want %s", got, root)
	}
	if st := gitRun(t, wt, "status", "--porcelain"); strings.TrimSpace(st) != "" {
		t.Errorf("the seeded index shows in git status:\n%s", st)
	}
}

// With nothing to start from, a worktree with no index is a state to fix and
// not a failure of GraphLume: the answer says so and names the command.
func TestServeRootWithoutAnIndexSaysWhatToRun(t *testing.T) {
	_, root := busyCheckout(t)
	wt := filepath.Join(t.TempDir(), "wt")
	gitRun(t, root, "worktree", "add", "-q", "-b", "feature", wt)
	t.Setenv(sharedstore.EnvShared, "off")
	got := askRoot(t, root, wt, "Late")
	if strings.Contains(got, "error_code: internal") || strings.Contains(got, "failed internally") {
		t.Errorf("a missing index is reported as an internal failure:\n%s", got)
	}
	if !strings.Contains(got, "UNKNOWN") || !strings.Contains(got, "graphlume init --index") || !strings.Contains(got, wt) {
		t.Errorf("the answer does not say which checkout has no index and what to run:\n%s", got)
	}
}

// A live index is not used when it was made under other project settings, or
// when this machine did not stamp it.
func TestLiveIndexRefused(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spoil func(t *testing.T, root, wt string)
	}{
		{"other settings", func(t *testing.T, _, wt string) {
			writeFiles(t, wt, map[string]string{".graphlume.yml": "index:\n  exclude: [\"gen/**\"]\n"})
		}},
		{"foreign stamp", func(t *testing.T, root, _ string) {
			db, err := store.Open(context.Background(), store.Options{Path: filepath.Join(root, IndexDir, IndexFile), SingleConn: true})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			if err := store.WriteStamp(context.Background(), db.DB, []byte("another machine")); err != nil {
				t.Fatal(err)
			}
		}},
		{"shared by others", func(t *testing.T, root, _ string) {
			if err := os.Chmod(filepath.Join(root, IndexDir, IndexFile), 0o666); err != nil { //nolint:gosec // G302: the unsafe mode is what is tested
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, root := busyCheckout(t)
			wt := filepath.Join(t.TempDir(), "wt")
			gitRun(t, root, "worktree", "add", "-q", "-b", "feature", wt)
			tc.spoil(t, root, wt)
			if from := seedFromSharedStore(context.Background(), testGlobal(t, wt)); from != "" {
				t.Errorf("started from %s", from)
			}
			if _, err := os.Stat(filepath.Join(wt, IndexDir, IndexFile)); err == nil {
				t.Error("a refused index left a copy behind")
			}
		})
	}
}

// A repository can commit .graphlume as a link to a directory outside it, or
// commit files in it. Seeding a worktree of one writes nothing there.
func TestSeedWritesNothingThroughACommittedIndexDir(t *testing.T) {
	for _, how := range []string{"link", "tracked"} {
		t.Run(how, func(t *testing.T) {
			_, root := busyCheckout(t)
			wt := filepath.Join(t.TempDir(), "wt")
			gitRun(t, root, "worktree", "add", "-q", "-b", "feature", wt)
			watched := filepath.Join(wt, IndexDir)
			if how == "link" {
				watched = t.TempDir()
				if err := os.Symlink(watched, filepath.Join(wt, IndexDir)); err != nil {
					t.Skip(err)
				}
			} else {
				writeFiles(t, wt, map[string]string{IndexDir + "/planted.txt": "x\n"})
			}
			gitRun(t, wt, "add", "-f", IndexDir)
			gitRun(t, wt, "-c", "commit.gpgsign=false", "commit", "-q", "--no-verify", "-m", "planted")
			before, _ := os.ReadDir(watched)
			got := askRoot(t, root, wt, "Late")
			if after, _ := os.ReadDir(watched); len(after) != len(before) {
				t.Errorf("seeding wrote into %s: %v", watched, after)
			}
			if strings.Contains(got, "late.go") {
				t.Errorf("answered from an index in a directory the repository supplied:\n%s", got)
			}
		})
	}
}
