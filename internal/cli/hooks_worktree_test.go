package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir,
		"-c", "user.email=t@example.com", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Hooks installed from a linked worktree go where Git reads them (the shared
// hooks directory), status and uninstall agree, and a commit in the worktree
// re-indexes the worktree, not the main checkout.
func TestHooksInstalledFromLinkedWorktreeRun(t *testing.T) {
	parallelTest(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(base, "main")
	wt := filepath.Join(base, "wt")
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, main, "init", "-q")
	if err := os.WriteFile(filepath.Join(main, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, main, "add", ".")
	gitIn(t, main, "commit", "-q", "-m", "init")
	gitIn(t, main, "worktree", "add", "-q", wt, "-b", "wt")

	// A stand-in binary that records the project it was asked to index. It
	// writes the record whole and renames it into place, so the record
	// existing is the hook's completion marker: once it is there, it is
	// complete.
	record := filepath.Join(base, "record.txt")
	bin := filepath.Join(base, "fakebin.sh")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" > " + shellQuote(record+".tmp") + "\n" +
		"mv " + shellQuote(record+".tmp") + " " + shellQuote(record) + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := InstallCommitHook(wt, bin); err != nil {
		t.Fatal(err)
	}

	gitHooks := gitIn(t, wt, "rev-parse", "--path-format=absolute", "--git-path", "hooks")
	if _, err := os.Stat(filepath.Join(gitHooks, "post-commit")); err != nil {
		t.Fatalf("hook is not where git reads hooks (%s): %v", gitHooks, err)
	}
	if _, err := os.Stat(filepath.Join(main, ".git", "worktrees", "wt", "hooks")); err == nil {
		t.Error("hooks were written into the worktree's private git directory, which git never reads")
	}
	if st := AllHooksStatus(wt); !st.PostCommit.Installed || !st.PostMerge.Installed || !st.PostCheckout.Installed {
		t.Errorf("status disagrees with install: %+v", st)
	}

	// A commit in the worktree runs the hook for the worktree.
	if err := os.WriteFile(filepath.Join(wt, "b.txt"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, wt, "add", ".")
	gitIn(t, wt, "commit", "-q", "-m", "second")
	got := waitForHookRecord(t, record)
	if !strings.Contains(got, "--project "+wt) {
		t.Errorf("the hook did not target the worktree %s; recorded %q", wt, got)
	}

	removed, err := UninstallCommitHook(wt)
	if err != nil || !removed {
		t.Fatalf("uninstall from the worktree: removed=%v err=%v", removed, err)
	}
	if st := AllHooksStatus(main); st.PostCommit.Installed {
		t.Error("hooks still installed after uninstall")
	}
}

// waitForHookRecord returns the stand-in's record once it exists. The hook
// starts the stand-in in the background after `git commit` has returned, so
// how long it takes depends only on how busy the machine is, and the wait has
// no budget of its own: it ends at the record, or, if the hook never ran,
// shortly before the test binary's own -timeout with a failure that says so.
func waitForHookRecord(t *testing.T, record string) string {
	t.Helper()
	deadline, bounded := t.Deadline()
	for {
		if b, err := os.ReadFile(record); err == nil {
			return string(b)
		}
		if bounded && time.Until(deadline) < 10*time.Second {
			t.Fatalf("the hook never wrote %s before the test binary's -timeout", record)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Without git to ask, a .git file (or its commondir) naming a directory
// outside the checkout is followed only to something shaped like a git
// directory; an arbitrary directory elsewhere is refused, not given hooks.
func TestHooksDirFromFilesRefusesGitdirOutside(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	elsewhere := t.TempDir()
	gitFile := filepath.Join(root, ".git")

	if err := os.WriteFile(gitFile, []byte("gitdir: "+elsewhere+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if dir, err := hooksDirFromFiles(root); err == nil {
		t.Fatalf("gitdir outside the checkout was followed to %s", dir)
	}

	// commondir pointing out of an in-repository gitdir is refused too.
	inner := filepath.Join(root, "wtgit")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inner, "commondir"), []byte(elsewhere+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gitFile, []byte("gitdir: wtgit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if dir, err := hooksDirFromFiles(root); err == nil {
		t.Fatalf("commondir outside the checkout was followed to %s", dir)
	}

	// A real shared git directory, as a linked worktree has, is accepted.
	if err := os.WriteFile(filepath.Join(elsewhere, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(elsewhere, "objects"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := hooksDirFromFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(elsewhere, "hooks") {
		t.Errorf("hooks dir = %s, want %s", dir, filepath.Join(elsewhere, "hooks"))
	}
}
