package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// TestALinkedWorktreeIsARepository: in a linked worktree (agents working in
// parallel use them) .git is a file naming the real git directory. History,
// HEAD and status must read through it.
func TestALinkedWorktreeIsARepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	main := t.TempDir()
	gitRun(t, main, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(main, "a.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitRun(t, main, "add", ".")
	gitRun(t, main, "commit", "-qm", "one")
	wt := filepath.Join(t.TempDir(), "wt")
	gitRun(t, main, "worktree", "add", "-q", "-b", "side", wt)
	if fi, err := os.Lstat(filepath.Join(wt, ".git")); err != nil || fi.IsDir() {
		t.Fatalf("expected a .git file in the worktree: %v", err)
	}
	r, err := Open(wt)
	if err != nil {
		t.Fatal(err)
	}
	if !r.IsRepo() {
		t.Fatalf("a linked worktree is not seen as a repository (%s)", r.Degraded())
	}
	ctx := context.Background()
	head, err := r.HeadSHA(ctx)
	if err != nil || len(head) < 7 {
		t.Errorf("HEAD = %q, %v", head, err)
	}
	commits, err := r.RecentCommits(ctx, 10)
	if err != nil || len(commits) != 1 {
		t.Errorf("history = %d commits, %v; want 1", len(commits), err)
	}
}
