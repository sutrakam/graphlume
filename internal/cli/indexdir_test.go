package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func trackedIndexDirRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git on PATH")
	}
	root := t.TempDir()
	gitRun(t, root, "init", "-q")
	writeFiles(t, root, map[string]string{
		"a.go":                        "package a\n",
		".graphlume/reindex.lock.pid": "x",
	})
	return root
}

// TestRefuseTrackedIndexDir: a repository that commits .graphlume/ supplies
// the files GraphLume writes there (pid files, logs, locks); it is refused.
func TestRefuseTrackedIndexDir(t *testing.T) {
	parallelTest(t)
	root := trackedIndexDirRepo(t)
	gitRun(t, root, "add", "-f", ".graphlume/reindex.lock.pid")
	gitRun(t, root, "commit", "-q", "-m", "x")
	err := refuseTrackedIndexDir(root)
	if err == nil || !strings.Contains(err.Error(), ".graphlume") || !strings.Contains(err.Error(), "git rm -r --cached .graphlume") {
		t.Fatalf("want refusal, got %v", err)
	}
}

func TestRefuseTrackedIndexDirAllowsUntracked(t *testing.T) {
	parallelTest(t)
	root := trackedIndexDirRepo(t)
	if err := refuseTrackedIndexDir(root); err != nil {
		t.Fatalf("untracked .graphlume refused: %v", err)
	}
}

// A git that does not answer in time has not said that nothing is committed.
// The check used to read that as "nothing there" and let a committed index
// through whenever the machine was busy.
func TestRefuseTrackedIndexDirRefusesWhenGitDoesNotAnswer(t *testing.T) {
	parallelTest(t)
	root := trackedIndexDirRepo(t)
	err := refuseTrackedIndexDirWithin(root, time.Nanosecond)
	if err == nil || !strings.Contains(err.Error(), "git did not answer") || !strings.Contains(err.Error(), ".graphlume") {
		t.Fatalf("want a refusal that names the timeout, got %v", err)
	}
	// Outside a repository git is not asked, so there is nothing to wait for.
	if err := refuseTrackedIndexDirWithin(t.TempDir(), time.Nanosecond); err != nil {
		t.Fatalf("a directory outside any repository was refused: %v", err)
	}
}

func TestRefuseTrackedIndexDirAllowsNonGit(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	writeFiles(t, root, map[string]string{".graphlume/reindex.lock.pid": "x"})
	if err := refuseTrackedIndexDir(root); err != nil {
		t.Fatalf("non-git directory refused: %v", err)
	}
}

// TestNameHolderRefusesLinkedPid: the pid sidecar is never written through a
// link the repository planted in its place.
func TestNameHolderRefusesLinkedPid(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(dir, "reindex.lock")
	if err := os.Symlink(victim, lockPath+".pid"); err != nil {
		t.Skip(err)
	}
	nameHolder(lockPath)
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("link target rewritten: %q", b)
	}
}

// TestMarkPendingRefusesLink: reindex.pending is never written through a
// link either.
func TestMarkPendingRefusesLink(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(dir, "reindex.pending")); err != nil {
		t.Skip(err)
	}
	markPending(dir)
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("link target rewritten: %q", b)
	}
}

// The check skips git only where git would find no repository: a committed
// .graphlume/ is still refused from a subdirectory, through a link into the
// repository, and in a linked worktree, whose .git is a file.
func TestRefuseTrackedIndexDirSkipsGitOnlyOutsideRepositories(t *testing.T) {
	parallelTest(t)
	root := trackedIndexDirRepo(t)
	writeFiles(t, root, map[string]string{"sub/.graphlume/x": "x"})
	gitRun(t, root, "add", "-f", ".graphlume/reindex.lock.pid", "sub/.graphlume/x")
	gitRun(t, root, "commit", "-q", "-m", "x")

	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(root, "sub"), link); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	wt := filepath.Join(t.TempDir(), "wt")
	gitRun(t, root, "worktree", "add", "-q", wt)
	for name, dir := range map[string]string{"subdirectory": filepath.Join(root, "sub"), "link": link, "worktree": wt} {
		if outsideAnyRepository(dir) {
			t.Errorf("%s: reported outside any repository", name)
		}
		if err := refuseTrackedIndexDir(dir); err == nil {
			t.Errorf("%s: a committed .graphlume/ was not refused", name)
		}
	}
	if plain := t.TempDir(); !outsideAnyRepository(plain) {
		t.Errorf("%s: a temporary directory reported inside a repository", plain)
	}
}
