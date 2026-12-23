package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestAtRevisionAnswersOldCallers: --at answers at an earlier commit, from a
// temporary index of that commit, labelled with it; the working tree's index
// still answers without it, and the temporary tree is gone afterwards.
func TestAtRevisionAnswersOldCallers(t *testing.T) {
	skipWithoutGitOrSh(t)
	root := isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	writeCallerCallee(t, root)
	gitRun(t, root, "init", "-q", "-b", "main")
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-q", "-m", "reload calls handle")
	first := gitRun(t, root, "rev-parse", "HEAD")
	writeFiles(t, root, map[string]string{"src/db/store.go": "package db\n\nfunc Reload() {}\n"})
	gitRun(t, root, "commit", "-q", "-am", "reload no longer calls handle")

	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	out, err := run(t, root, "callers", "Handle")
	if err != nil {
		t.Fatalf("callers at the working tree: %v\n%s", err, out)
	}
	if strings.Contains(out, "Reload") {
		t.Fatalf("the working tree's index still has the removed call:\n%s", out)
	}

	// At a terminal, the build of the temporary checkout still asks nothing:
	// its output goes nowhere, so a question would wait unseen.
	prevTTY := setupInteractive
	t.Cleanup(func() { setupInteractive = prevTTY })
	asked := 0
	setupInteractive = func() bool { asked++; return true }
	out, err = run(t, root, "--at", "HEAD~1", "callers", "Handle")
	setupInteractive = prevTTY
	if err != nil {
		t.Fatalf("callers --at HEAD~1: %v\n%s", err, out)
	}
	if asked != 0 {
		t.Errorf("the --at build consulted the terminal %d times; it must ask nothing", asked)
	}
	reg, err := os.ReadFile(filepath.Join(home, ".graphlume", "registry.json"))
	if err != nil {
		t.Fatalf("no registry after init: %v", err)
	}
	if strings.Contains(string(reg), "graphlume-at-") {
		t.Errorf("the temporary checkout was recorded in the project registry:\n%s", reg)
	}
	if !strings.Contains(out, "Reload") {
		t.Errorf("--at HEAD~1 does not answer with the caller that commit had:\n%s", out)
	}
	if !strings.Contains(out, first[:12]) {
		t.Errorf("the answer is not labelled with the commit %s:\n%s", first[:12], out)
	}
	if wt := gitRun(t, root, "worktree", "list", "--porcelain"); strings.Count(wt, "worktree ") != 1 {
		t.Errorf("the temporary tree is still registered:\n%s", wt)
	}

	// A command that writes an index is refused rather than pointed at the
	// revision's index.
	if out, err := run(t, root, "--at", "HEAD~1", "index"); err == nil || !strings.Contains(err.Error(), "--at") {
		t.Errorf("index --at was not refused (err %v):\n%s", err, out)
	}
}

// oneBuildAtATime: a second build waits for the first, and a waiting call
// whose context ends gives up without building.
func TestOneBuildAtATime(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	running, most := 0, 0
	build := oneBuildAtATime(func(ctx context.Context, tree string) (string, error) {
		mu.Lock()
		running++
		if running > most {
			most = running
		}
		mu.Unlock()
		if tree == "first" {
			close(started)
			<-release
		}
		mu.Lock()
		running--
		mu.Unlock()
		return tree, nil
	})
	done := make(chan struct{})
	go func() { _, _ = build(context.Background(), "first"); close(done) }()
	<-started

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := build(ctx, "cancelled"); err == nil {
		t.Error("a call waiting its turn built after its context ended")
	}

	second := make(chan struct{})
	go func() { _, _ = build(context.Background(), "second"); close(second) }()
	close(release)
	<-done
	<-second
	if most != 1 {
		t.Errorf("%d builds ran at once; want 1", most)
	}
}
