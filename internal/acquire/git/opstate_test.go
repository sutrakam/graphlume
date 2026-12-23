package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOperationInProgressEachKind(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	runGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	runGit(root, "init")
	runGit(root, "config", "user.email", "test@example.com")
	runGit(root, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(root, "add", "a.go")
	runGit(root, "commit", "-m", "init")

	if op, ok := OperationInProgress(root); ok {
		t.Fatalf("clean repo reported %q, want false", op)
	}

	gitDir := filepath.Join(root, ".git")
	cases := []struct {
		marker string
		isDir  bool
		wantOp string
	}{
		{"rebase-merge", true, "rebase"},
		{"rebase-apply", true, "rebase"},
		{"MERGE_HEAD", false, "merge"},
		{"CHERRY_PICK_HEAD", false, "cherry-pick"},
		{"REVERT_HEAD", false, "revert"},
		{"sequencer", true, "sequencer"},
		{"BISECT_LOG", false, "bisect"},
	}

	for _, tc := range cases {
		p := filepath.Join(gitDir, tc.marker)
		if tc.isDir {
			if err := os.MkdirAll(p, 0o750); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := os.WriteFile(p, []byte("deadbeef\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		op, ok := OperationInProgress(root)
		if !ok || op != tc.wantOp {
			t.Errorf("%s: got (%q, %v), want (%q, true)", tc.marker, op, ok, tc.wantOp)
		}
		_ = os.RemoveAll(p)
	}

	// Linked worktree: .git is a file; git rev-parse --git-dir resolves it.
	wt := filepath.Join(t.TempDir(), "wt")
	runGit(root, "worktree", "add", "-b", "wt-branch", wt)
	wtGitDir := runGit(wt, "rev-parse", "--git-dir")
	if !filepath.IsAbs(wtGitDir) {
		wtGitDir = filepath.Join(wt, wtGitDir)
	}
	if err := os.WriteFile(filepath.Join(wtGitDir, "MERGE_HEAD"), []byte("deadbeef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if op, ok := OperationInProgress(wt); !ok || op != "merge" {
		t.Errorf("worktree MERGE_HEAD: got (%q, %v), want (merge, true)", op, ok)
	}
	if op, ok := OperationInProgress(root); ok {
		t.Errorf("main repo reported %q for worktree merge", op)
	}
}

// OperationInProgress is asked before every tool call of a server. It asks
// git for the git directory once per work tree, not once per call, and still
// sees an operation that starts or ends afterwards, a repository created
// where there was none, and a linked worktree whose pointer moved.
func TestOperationInProgressAsksGitOncePerWorkTree(t *testing.T) {
	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	asks := func(f func()) int64 {
		before := gitDirAsks.Load()
		f()
		return gitDirAsks.Load() - before
	}

	// No repository yet: the answer is no, and it is not asked again while
	// there is still none.
	root := t.TempDir()
	if n := asks(func() {
		for i := 0; i < 5; i++ {
			if op, ok := OperationInProgress(root); ok {
				t.Fatalf("no repository, got %q", op)
			}
		}
	}); n != 1 {
		t.Errorf("git was asked %d times about a directory with no repository, want 1", n)
	}

	// A repository appears: asked once more, then never while it stands.
	runGit(root, "init")
	runGit(root, "config", "user.email", "test@example.com")
	runGit(root, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(root, "add", "a.go")
	runGit(root, "commit", "-m", "init")
	merge := filepath.Join(root, ".git", "MERGE_HEAD")
	if n := asks(func() {
		for i := 0; i < 20; i++ {
			if op, ok := OperationInProgress(root); ok {
				t.Fatalf("clean repository reported %q", op)
			}
		}
		if err := os.WriteFile(merge, []byte("deadbeef\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if op, ok := OperationInProgress(root); !ok || op != "merge" {
			t.Errorf("a merge that began after the first call was not seen: %q %v", op, ok)
		}
		if err := os.Remove(merge); err != nil {
			t.Fatal(err)
		}
		if op, ok := OperationInProgress(root); ok {
			t.Errorf("a merge that ended is still reported: %q", op)
		}
	}); n != 1 {
		t.Errorf("git was asked %d times about one repository over 22 calls, want 1", n)
	}

	// A linked worktree has its own git directory, found through its .git
	// file; when that file is rewritten the directory is resolved again.
	wt := filepath.Join(t.TempDir(), "wt")
	runGit(root, "worktree", "add", "-q", wt, "-b", "side")
	if _, ok := OperationInProgress(wt); ok {
		t.Fatal("a clean worktree reported an operation")
	}
	wtGit, ok := resolveGitDir(wt)
	if !ok || !strings.Contains(filepath.ToSlash(wtGit), "/worktrees/") {
		t.Fatalf("worktree git directory = %q %v", wtGit, ok)
	}
	if err := os.WriteFile(filepath.Join(wtGit, "CHERRY_PICK_HEAD"), []byte("deadbeef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if n := asks(func() {
		if op, ok := OperationInProgress(wt); !ok || op != "cherry-pick" {
			t.Errorf("an operation in a linked worktree was not seen: %q %v", op, ok)
		}
		if _, ok := OperationInProgress(root); ok {
			t.Error("the worktree's operation was reported for the main checkout")
		}
	}); n != 0 {
		t.Errorf("git was asked %d more times, want 0", n)
	}
	moved := filepath.Join(filepath.Dir(wt), "moved")
	runGit(root, "worktree", "move", wt, moved)
	if n := asks(func() {
		if op, ok := OperationInProgress(moved); !ok || op != "cherry-pick" {
			t.Errorf("the moved worktree's operation was not seen: %q %v", op, ok)
		}
	}); n != 1 {
		t.Errorf("a new root was resolved with %d asks, want 1", n)
	}
	// The pointer file of a root already resolved is rewritten: asked again.
	dotGit := filepath.Join(moved, ".git")
	raw, err := os.ReadFile(dotGit)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dotGit, append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if n := asks(func() { OperationInProgress(moved) }); n != 1 {
		t.Errorf("a rewritten .git file was followed by %d asks, want 1", n)
	}
}
