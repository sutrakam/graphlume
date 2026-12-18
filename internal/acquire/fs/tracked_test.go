package fs

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
)

// CLI end-to-end N1: after a kill -9 during index --full, the next index
// reported "Deleted: 1" for .gitleaks.toml, a tracked file gitleaks' own
// .gitignore names. The listing of tracked-but-ignored files had failed, the
// failure read as "none", and that one walk dropped the file. A git that
// does not answer is now an error of the walk; one that refuses the
// repository outright is the walk as before, the same on every run.
func TestTrackedIgnoredListingThatHangsFailsTheWalk(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in git is a shell script")
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		".gitignore":     ".gitleaks.toml\n",
		".gitleaks.toml": "title = \"x\"\n",
		"a.go":           "package a\n",
	})
	for _, args := range [][]string{
		{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "T"},
		{"add", ".gitignore", "a.go"}, {"add", "-f", ".gitleaks.toml"}, {"commit", "-qm", "init"},
	} {
		if out, err := exec.Command(realGit, append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if got := indexedPaths(walkTree(t, root, config.Defaults())); !slices.Contains(got, ".gitleaks.toml") {
		t.Fatalf("with a working git the tracked, ignored file is not indexed: %v", got)
	}

	stand := func(t *testing.T, body string) {
		t.Helper()
		bin := t.TempDir()
		script := "#!/bin/sh\ncase \" $* \" in *\" ls-files \"*) " + body + " ;; esac\nexec '" + realGit + "' \"$@\"\n"
		if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	prev := gitListTimeout
	gitListTimeout = 300 * time.Millisecond
	t.Cleanup(func() { gitListTimeout = prev })

	t.Run("hangs", func(t *testing.T) {
		stand(t, "sleep 5")
		// Either listing may be the one that hangs: the tracked directories
		// (read by NewWalker) or the tracked, ignored files (by the walk).
		w, err := NewWalker(root, config.Defaults())
		if err == nil {
			var got []Discovered
			if got, err = w.Walk(context.Background()); err == nil {
				t.Fatalf("a walk whose git listing hung succeeded with %v", indexedPaths(got))
			}
		}
		if !strings.Contains(err.Error(), "did not answer") {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("refuses", func(t *testing.T) {
		gitListTimeout = 30 * time.Second
		stand(t, "echo 'fatal: refused' >&2; exit 128")
		if got := indexedPaths(walkTree(t, root, config.Defaults())); slices.Contains(got, ".gitleaks.toml") || !slices.Contains(got, "a.go") {
			t.Errorf("a git that refuses the repository: indexed %v, want the walk as without git", got)
		}
	})
}

// CLI end-to-end W1: watch keeps one walker across updates. With report/
// added to .gitignore (its files still tracked), the second walk of that
// walker dropped report/, because the set of tracked, ignored files was the
// one read by the first walk.
func TestTrackedIgnoredIsReadAgainByEachWalk(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		".gitignore":     ".gitleaks.toml\n",
		".gitleaks.toml": "title = \"x\"\n",
		"a.go":           "package a\n",
		"report/r.go":    "package report\n",
	})
	for _, args := range [][]string{
		{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "T"},
		{"add", ".gitignore", "a.go", "report/r.go"}, {"add", "-f", ".gitleaks.toml"}, {"commit", "-qm", "init"},
	} {
		if out, err := exec.Command(realGit, append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	w, err := NewWalker(root, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	walk := func() []string {
		got, err := w.Walk(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return indexedPaths(got)
	}
	if got := walk(); !slices.Contains(got, "report/r.go") || !slices.Contains(got, ".gitleaks.toml") {
		t.Fatalf("first walk: %v", got)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(".gitleaks.toml\nreport/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := walk(); !slices.Contains(got, "report/r.go") {
		t.Errorf("after report/ was added to .gitignore the same walker dropped the tracked report/r.go: %v", got)
	}
}
