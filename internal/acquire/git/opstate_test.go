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
