package fs

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// CLI end-to-end IN-D4: a file named in .git/info/exclude, or in the file
// core.excludesFile names, was indexed although git ignores it.
func TestGitExcludeFilesAreHonoured(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	root := t.TempDir()
	global := filepath.Join(t.TempDir(), "global-ignore")
	writeTree(t, root, map[string]string{
		"a.go":                "package a\n",
		"info_excluded.go":    "package a\n",
		"global_excluded.go":  "package a\n",
		"tracked_excluded.go": "package a\n",
	})
	for _, args := range [][]string{
		{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "T"},
		{"config", "core.excludesFile", global},
		{"add", "a.go", "tracked_excluded.go"}, {"commit", "-qm", "init"},
	} {
		if out, err := exec.Command(realGit, append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte("info_excluded.go\ntracked_excluded.go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(global, []byte("global_excluded.go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := indexedPaths(walkTree(t, root, config.Defaults()))
	for _, p := range []string{"info_excluded.go", "global_excluded.go"} {
		if slices.Contains(got, p) {
			t.Errorf("%s is indexed although git ignores it: %v", p, got)
		}
	}
	// A tracked file is kept whatever an ignore rule says, as in git.
	for _, p := range []string{"a.go", "tracked_excluded.go"} {
		if !slices.Contains(got, p) {
			t.Errorf("%s is missing: %v", p, got)
		}
	}
}

// CLI end-to-end IN-D5: a committed node_modules (or Pods, __pycache__) tree
// was indexed, though the guide says a repository can never make GraphLume
// index node_modules. A tracked build/ stays source, as before.
func TestTrackedDependencyDirsAreNotIndexed(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	root := t.TempDir()
	files := map[string]string{
		"a.go":                  "package a\n",
		"node_modules/pkg/f.js": "module.exports = 1\n",
		"Pods/x/p.m":            "int p;\n",
		"__pycache__/m.py":      "x = 1\n",
		"build/gen.go":          "package build\n",
	}
	writeTree(t, root, files)
	args := [][]string{{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "T"}, {"add", "-f", "."}, {"commit", "-qm", "init"}}
	for _, a := range args {
		if out, err := exec.Command(realGit, append([]string{"-C", root}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", a, err, out)
		}
	}
	got := indexedPaths(walkTree(t, root, config.Defaults()))
	for _, p := range []string{"node_modules/pkg/f.js", "Pods/x/p.m", "__pycache__/m.py"} {
		if slices.Contains(got, p) {
			t.Errorf("%s is indexed: %v", p, got)
		}
	}
	for _, p := range []string{"a.go", "build/gen.go"} {
		if !slices.Contains(got, p) {
			t.Errorf("%s is missing: %v", p, got)
		}
	}
}
