package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestChangedPathsBetweenReadsTwoCommitsNotTheWorkingTree pins that a head
// revision is diffed as committed: a working-tree edit and an untracked file
// are not part of a pull request fetched into a ref.
func TestChangedPathsBetweenReadsTwoCommitsNotTheWorkingTree(t *testing.T) {
	if gitBinary() == "" {
		t.Skip("no git binary")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com",
			"-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("a.go", "package a\n")
	git("add", ".")
	git("commit", "-q", "-m", "init")
	git("tag", "base")
	git("checkout", "-q", "-b", "pr")
	write("pr.go", "package a\n")
	git("add", ".")
	git("commit", "-q", "-m", "pr")
	git("tag", "tip")
	git("checkout", "-q", "base")
	write("a.go", "package a // dirty\n")
	write("untracked.go", "package a\n")

	got, err := ChangedPathsBetween(context.Background(), dir, "base", "tip")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Path != "pr.go" {
		t.Fatalf("ChangedPathsBetween = %+v, want only pr.go", got)
	}
}
