package janitor

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestSweepUnregistersAnAbandonedRevisionWorktree pins that the temporary
// --at build directories are swept, and that the worktree registration they
// left in the repository goes with them, while another repository's
// worktree that does not point back at the swept directory is kept.
func TestSweepUnregistersAnAbandonedRevisionWorktree(t *testing.T) {
	if !slices.Contains(Prefixes, "graphlume-at-") {
		t.Fatalf("Prefixes %v lack the --at build directories", Prefixes)
	}
	root := t.TempDir()
	repo := t.TempDir()
	dir := filepath.Join(root, "graphlume-at-abc1234-1")
	ownedBy(t, dir, deadPID)
	tree := filepath.Join(dir, "tree")
	admin := filepath.Join(repo, ".git", "worktrees", "tree")
	foreign := filepath.Join(repo, ".git", "worktrees", "other")
	for _, d := range []string{tree, admin, foreign} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(tree, ".git"), "gitdir: "+admin+"\n")
	write(filepath.Join(admin, "gitdir"), filepath.Join(tree, ".git")+"\n")
	write(filepath.Join(foreign, "gitdir"), "/elsewhere/.git\n")
	age(t, dir, 2*time.Hour)

	removed := SweepIn(root, Prefixes, time.Now())
	if len(removed) != 1 {
		t.Fatalf("removed %v, want the abandoned --at directory", removed)
	}
	if _, err := os.Stat(admin); !os.IsNotExist(err) {
		t.Errorf("worktree registration %s still there (err %v)", admin, err)
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Errorf("unrelated registration removed: %v", err)
	}
}
