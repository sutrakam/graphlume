package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
)

// TestWatchLeaseIsOnePerIndex: a second watcher on the same index is told
// the first has it, and hooks can see a live watcher; once the first lets
// go, the lease is free again.
func TestWatchLeaseIsOnePerIndex(t *testing.T) {
	parallelTest(t)
	meta := t.TempDir()
	if watchedByOther(meta) {
		t.Fatal("no watcher yet, but reported watched")
	}
	if _, err := os.Stat(watchLeasePath(meta)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("probing created the lease file: %v", err)
	}
	first, err := acquireWatchLease(meta)
	if err != nil {
		t.Fatal(err)
	}
	if !watchedByOther(meta) {
		t.Fatal("a held lease is not reported as watched")
	}
	_, err = acquireWatchLease(meta)
	if !errors.Is(err, errAlreadyWatched) || !strings.Contains(err.Error(), "pid") {
		t.Fatalf("second lease: %v, want errAlreadyWatched naming the pid", err)
	}
	if err := first.Unlock(); err != nil {
		t.Fatal(err)
	}
	if watchedByOther(meta) {
		t.Fatal("a released lease is still reported as watched")
	}
	again, err := acquireWatchLease(meta)
	if err != nil {
		t.Fatalf("lease after release: %v", err)
	}
	_ = again.Unlock()
}

// TestRewriteInProgress follows git's own rebase state, in a linked
// worktree too, where the state lives in the worktree's git directory.
func TestRewriteInProgress(t *testing.T) {
	parallelTest(t)
	root := newRepo(t)
	if git.RewriteInProgress(root) {
		t.Fatal("no rebase, but reported in progress")
	}
	for _, name := range []string{"rebase-merge", "rebase-apply"} {
		dir := filepath.Join(root, ".git", name)
		if err := os.Mkdir(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if !git.RewriteInProgress(root) {
			t.Fatalf("%s present, but not reported", name)
		}
		_ = os.Remove(dir)
	}
	wtGit := filepath.Join(root, ".git", "worktrees", "wt")
	wt := filepath.Join(t.TempDir(), "wt")
	for _, d := range []string{wtGit, wt} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+wtGit+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(wtGit, "rebase-merge"), 0o750); err != nil {
		t.Fatal(err)
	}
	if !git.RewriteInProgress(wt) || git.RewriteInProgress(root) {
		t.Fatal("a linked worktree's rebase must be its own")
	}
}

// TestPostRewriteHookRunsOnceAfterRebase: the post-rewrite block runs only
// for a rebase (an amend already ran post-commit) and tells auto-index the
// rebase is over, since git runs the hook with its rebase state still on disk.
func TestPostRewriteHookRunsOnceAfterRebase(t *testing.T) {
	parallelTest(t)
	body := hookBody("graphlume", "post-rewrite")
	for _, want := range []string{`[ "$1" = "rebase" ]`, "auto-index --after-rewrite"} {
		if !strings.Contains(body, want) {
			t.Errorf("post-rewrite block lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(hookBody("graphlume", "post-commit"), "--after-rewrite") {
		t.Error("post-commit must not claim a rebase ended")
	}
}

// TestWatchTargetsMostRecentFirst: watch --all watches "always" projects,
// then the most recently used up to the cap, never a disabled one or one
// whose index is gone.
func TestWatchTargetsMostRecentFirst(t *testing.T) {
	parallelTest(t)
	indexed := func(name string) string {
		root := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(filepath.Dir(projectIndexPath(root)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(projectIndexPath(root), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return root
	}
	at := func(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }
	reg := &multirepo.GlobalRegistry{Projects: []multirepo.ProjectEntry{
		{Name: "old", RootPath: indexed("old"), LastIndexedAt: at(72 * time.Hour)},
		{Name: "new", RootPath: indexed("new"), LastIndexedAt: at(time.Hour)},
		{Name: "queried", RootPath: indexed("queried"), LastIndexedAt: at(96 * time.Hour), LastQueriedAt: at(time.Minute)},
		{Name: "pinned", RootPath: indexed("pinned"), WatchPolicy: "always", LastIndexedAt: at(1000 * time.Hour)},
		{Name: "off", RootPath: indexed("off"), WatchPolicy: "disabled", LastIndexedAt: at(time.Second)},
		{Name: "gone", RootPath: filepath.Join(t.TempDir(), "gone"), LastIndexedAt: at(time.Second)},
	}}
	var names []string
	for _, w := range watchTargets(reg, 3) {
		names = append(names, w.name)
	}
	if got, want := strings.Join(names, ","), "pinned,queried,new"; got != want {
		t.Fatalf("watched %s, want %s", got, want)
	}
}

// TestPrefixWriterMarksEveryLine: watch --all names the repository on every
// line, also when a line arrives in pieces.
func TestPrefixWriterMarksEveryLine(t *testing.T) {
	parallelTest(t)
	var buf bytes.Buffer
	w := &prefixWriter{prefix: "[a] ", w: &buf}
	_, _ = w.Write([]byte("one\ntw"))
	_, _ = w.Write([]byte("o\nthree\n"))
	if got, want := buf.String(), "[a] one\n[a] two\n[a] three\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestPruneCompilerCacheKeepsRegisteredAndRecent: only an unregistered
// repository's cache unchanged for the age limit is removed, at most once a
// day unless forced.
func TestPruneCompilerCacheKeepsRegisteredAndRecent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("LocalAppData", filepath.Join(home, "cache"))
	base, err := pipeline.CompilerCacheBase()
	if err != nil {
		t.Fatal(err)
	}
	mk := func(key string, age time.Duration) string {
		dir := filepath.Join(base, key)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(dir, "index.scip")
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-age)
		for _, p := range []string{f, dir} {
			_ = os.Chtimes(p, old, old)
		}
		return dir
	}
	stale := mk("aaaaaaaaaaaaaaaa", 60*24*time.Hour)
	kept := mk("bbbbbbbbbbbbbbbb", 60*24*time.Hour)
	recent := mk("cccccccccccccccc", time.Hour)
	n, _, err := pipeline.PruneCompilerCache(map[string]bool{"bbbbbbbbbbbbbbbb": true}, 30*24*time.Hour, false)
	if err != nil || n != 1 {
		t.Fatalf("pruned %d (%v), want 1", n, err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Error("the stale unregistered cache was kept")
	}
	for _, d := range []string{kept, recent} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("%s removed: %v", filepath.Base(d), err)
		}
	}
	mk("dddddddddddddddd", 60*24*time.Hour)
	if n, _, _ := pipeline.PruneCompilerCache(nil, 30*24*time.Hour, false); n != 0 {
		t.Fatalf("a second prune within the day removed %d", n)
	}
	if n, _, _ := pipeline.PruneCompilerCache(map[string]bool{"bbbbbbbbbbbbbbbb": true}, 30*24*time.Hour, true); n != 1 {
		t.Fatalf("a forced prune removed %d, want 1", n)
	}
}

// TestAutoIndexDefersToWatcherAndRebase: a hook's auto-index leaves its
// update to a running watcher, and puts it off while a rebase is under way;
// the post-rewrite hook's --after-rewrite runs it although git still has the
// rebase state on disk.
func TestAutoIndexDefersToWatcherAndRebase(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, root, map[string]string{
		"go.mod": "module example.com/ai\n\ngo 1.22\n",
		"a.go":   "package ai\n\nfunc A() int { return 1 }\n",
	})
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	meta := filepath.Join(root, IndexDir)
	pending := filepath.Join(meta, "reindex.pending")
	status := filepath.Join(meta, "reindex.status")
	ran := func() bool { _, err := os.Stat(status); return err == nil }

	lease, err := acquireWatchLease(meta)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "auto-index"); err != nil {
		t.Fatalf("auto-index: %v\n%s", err, out)
	}
	if _, err := os.Stat(pending); err != nil || ran() {
		t.Fatalf("with a watcher: pending %v, ran %v; want pending left for the watcher and no pass", err, ran())
	}
	_ = lease.Unlock()
	_ = os.Remove(pending)

	if err := os.Mkdir(filepath.Join(root, ".git", "rebase-merge"), 0o750); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "auto-index"); err != nil {
		t.Fatalf("auto-index mid-rebase: %v\n%s", err, out)
	}
	if _, err := os.Stat(pending); err != nil || ran() {
		t.Fatalf("mid-rebase: pending %v, ran %v; want it put off", err, ran())
	}
	if out, err := run(t, root, "auto-index", "--after-rewrite"); err != nil {
		t.Fatalf("auto-index --after-rewrite: %v\n%s", err, out)
	}
	if !ran() {
		t.Fatal("--after-rewrite did not run the pass")
	}
}
