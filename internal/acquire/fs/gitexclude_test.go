package fs

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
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

// Re-measurement regression: honouring git's exclude files added 0.10 s to a
// no-change update (gitleaks 0.42 -> 0.56 s), because asking for their names
// cost five git runs: a filter-driver listing before each config query, and
// the core.excludesFile query run twice when it is unset (exit status 1). The
// names now cost the two queries themselves, run once each.
func TestGitExcludeLookupRunsEachQueryOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in git is a shell script")
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	root := t.TempDir()
	writeTree(t, root, map[string]string{"a.go": "package a\n", "info_excluded.go": "package a\n"})
	if out, err := exec.Command(realGit, "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte("info_excluded.go\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "runs")
	script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\nexec '" + realGit + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	got := indexedPaths(walkTree(t, root, config.Defaults()))
	if slices.Contains(got, "info_excluded.go") || !slices.Contains(got, "a.go") {
		t.Fatalf("indexed %v, want a.go without info_excluded.go", got)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var excludesFile, infoExclude, filterLists int
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		switch {
		case strings.Contains(line, "config --path --get core.excludesFile"):
			excludesFile++
		case strings.Contains(line, "rev-parse --git-path info/exclude"):
			infoExclude++
		case strings.Contains(line, "--get-regexp ^filter"):
			filterLists++
		}
	}
	if excludesFile != 1 || infoExclude != 1 {
		t.Errorf("core.excludesFile asked %d times, info/exclude %d times; want once each:\n%s", excludesFile, infoExclude, data)
	}
	// The walk's own ls-files listings each keep their filter-driver guard;
	// the config query adds none.
	if lsFiles := strings.Count(string(data), " ls-files "); filterLists > lsFiles {
		t.Errorf("%d filter-driver listings for %d ls-files runs: the config query ran one too:\n%s", filterLists, lsFiles, data)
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
