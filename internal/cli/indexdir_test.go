package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
