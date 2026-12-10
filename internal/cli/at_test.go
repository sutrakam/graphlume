package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestAtRevisionAnswersOldCallers: --at answers at an earlier commit, from a
// temporary index of that commit, labelled with it; the working tree's index
// still answers without it, and the temporary tree is gone afterwards.
func TestAtRevisionAnswersOldCallers(t *testing.T) {
	skipWithoutGitOrSh(t)
	root := isolate(t)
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

	out, err = run(t, root, "--at", "HEAD~1", "callers", "Handle")
	if err != nil {
		t.Fatalf("callers --at HEAD~1: %v\n%s", err, out)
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
