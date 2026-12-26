package gitexec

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
)

// hermeticGit makes every git run in the test read only the repository's own
// config, and returns a repository with one commit.
func hermeticGit(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the planted programs are shell scripts")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	plainGit(t, dir, "init", "-q")
	plainGit(t, dir, "config", "user.name", "t")
	plainGit(t, dir, "config", "user.email", "t@example.invalid")
	plainGit(t, dir, "config", "commit.gpgsign", "false")
	writeFile(t, filepath.Join(dir, "a.go"), "package a\n")
	plainGit(t, dir, "add", "a.go")
	plainGit(t, dir, "commit", "-q", "-m", "one")
	return dir
}

// plainGit runs git without this package's protections, to set a fixture up.
func plainGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// plantMarker writes a script that creates marker when run and passes its
// standard input through.
func plantMarker(t *testing.T, dir, name, marker string) string {
	t.Helper()
	script := filepath.Join(dir, name)
	writeFile(t, script, "#!/bin/sh\ntouch '"+marker+"'\ncat\n")
	return script
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestGitexecNeutralisesFsmonitor(t *testing.T) {
	dir := hermeticGit(t)
	scripts := t.TempDir()
	marker := filepath.Join(scripts, "fsmonitor-ran")
	hook := plantMarker(t, scripts, "fsmonitor.sh", marker)
	plainGit(t, dir, "config", "core.fsmonitor", hook)

	// Control: plain git runs the configured hook, so the test can see it.
	_ = exec.Command("git", "-C", dir, "status", "--porcelain").Run()
	if !exists(marker) {
		t.Skip("this git does not run a configured fsmonitor hook")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}

	out, err := Command(context.Background(), dir, "status", "--porcelain").CombinedOutput()
	if err != nil {
		t.Fatalf("status through gitexec: %v\n%s", err, out)
	}
	if exists(marker) {
		t.Fatal("the repository's fsmonitor hook ran through gitexec")
	}
}

func TestGitexecNeutralisesFilters(t *testing.T) {
	dir := hermeticGit(t)
	scripts := t.TempDir()
	clean := filepath.Join(scripts, "clean-ran")
	smudge := filepath.Join(scripts, "smudge-ran")
	process := filepath.Join(scripts, "process-ran")
	plainGit(t, dir, "config", "filter.evil.clean", plantMarker(t, scripts, "clean.sh", clean))
	plainGit(t, dir, "config", "filter.evil.smudge", plantMarker(t, scripts, "smudge.sh", smudge))
	plainGit(t, dir, "config", "filter.evil.required", "true")
	// A driver whose name holds a dot, configured only for a long-running
	// process, in the user's global config rather than the repository's.
	plainGit(t, dir, "config", "--global", "filter.dotted.name.process", plantMarker(t, scripts, "process.sh", process))
	plainGit(t, dir, "config", "--global", "filter.dotted.name.required", "true")
	writeFile(t, filepath.Join(dir, ".gitattributes"), "*.txt filter=evil\n*.dat filter=dotted.name\n")
	writeFile(t, filepath.Join(dir, "a.txt"), "hello\n")
	writeFile(t, filepath.Join(dir, "b.dat"), "data\n")

	// Control: plain git runs both drivers, so the test can see them.
	_ = exec.Command("git", "-C", dir, "hash-object", "a.txt").Run()
	_ = exec.Command("git", "-C", dir, "hash-object", "b.dat").Run()
	if !exists(clean) || !exists(process) {
		t.Fatal("plain git did not run the planted filter drivers; the fixture is wrong")
	}
	for _, m := range []string{clean, process} {
		if err := os.Remove(m); err != nil {
			t.Fatal(err)
		}
	}

	ctx := context.Background()
	run := func(args ...string) {
		t.Helper()
		if out, err := Command(ctx, dir, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v through gitexec: %v\n%s", args, err, out)
		}
	}
	run("add", ".gitattributes", "a.txt", "b.dat") // clean, process
	run("status", "--porcelain")
	run("diff", "--cached", "--stat")
	run("-c", "commit.gpgsign=false", "commit", "-q", "-m", "two")
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "b.dat")); err != nil {
		t.Fatal(err)
	}
	run("checkout", "--", "a.txt", "b.dat") // smudge, process
	for _, m := range []string{clean, smudge, process} {
		if exists(m) {
			t.Errorf("a configured filter driver ran through gitexec: %s", filepath.Base(m))
		}
	}
}

func TestGitexecGlobalOptions(t *testing.T) {
	cmd := Command(context.Background(), "/repo", "status")
	args := cmd.Args[1:]
	for _, want := range [][]string{
		{"-C", "/repo"},
		{"-c", "core.fsmonitor=false"},
		{"-c", "submodule.recurse=false"},
		{"--no-optional-locks"},
	} {
		if !containsRun(args, want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
	if args[len(args)-1] != "status" {
		t.Errorf("the subcommand is not last: %q", args)
	}
	if !slices.Contains(cmd.Env, "GIT_TERMINAL_PROMPT=0") {
		t.Error("git may prompt for credentials")
	}
}

// A query that reads no working-tree file skips the driver listing (one git
// run, not two), and still runs no program the repository names; anything
// that may read content keeps the guard.
func TestObjectOnlyCommandsSkipTheDriverListing(t *testing.T) {
	for _, c := range []struct {
		args []string
		may  bool
	}{
		{[]string{"rev-parse", "--git-path", "hooks"}, false},
		{[]string{"-c", "log.showSignature=false", "--no-pager", "rev-parse", "HEAD"}, false},
		{[]string{"merge-base", "a", "b"}, false},
		{[]string{"config", "--path", "--get", "core.excludesFile"}, false},
		{[]string{"cat-file", "--batch"}, false},
		{[]string{"cat-file", "--batch", "--filters"}, true},
		{[]string{"cat-file", "--textconv", "HEAD:a"}, true},
		{[]string{"-c", "rev-parse", "status"}, true},
		{[]string{"status", "--porcelain"}, true},
		{[]string{"diff"}, true},
		{[]string{"ls-files", "-z"}, false},
		{[]string{"--no-pager", "ls-files", "-z", "-c", "-i", "--exclude-standard"}, false},
		{[]string{"ls-files", "-z", "--", "-m"}, false}, // a path named -m
		{[]string{"ls-files", "-m"}, true},
		{[]string{"ls-files", "-z", "--modified"}, true},
		{[]string{"ls-files", "-zm"}, true},
		{[]string{"ls-files", "--eol"}, true},
		{[]string{"ls-files", "some/path"}, true},
		{[]string{"--no-pager"}, true},
		{nil, true},
	} {
		if got := mayRunFilters(c.args); got != c.may {
			t.Errorf("mayRunFilters(%q) = %v, want %v", c.args, got, c.may)
		}
	}

	dir := hermeticGit(t)
	scripts := t.TempDir()
	clean := filepath.Join(scripts, "clean-ran")
	fsmon := filepath.Join(scripts, "fsmonitor-ran")
	plainGit(t, dir, "config", "filter.evil.clean", plantMarker(t, scripts, "clean.sh", clean))
	plainGit(t, dir, "config", "core.fsmonitor", plantMarker(t, scripts, "fsmonitor.sh", fsmon))
	writeFile(t, filepath.Join(dir, ".gitattributes"), "* filter=evil\n")
	ctx := context.Background()
	if args := Command(ctx, dir, "rev-parse", "--git-path", "hooks").Args; slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "filter.") }) {
		t.Errorf("rev-parse listed the filter drivers: %q", args)
	}
	if args := Command(ctx, dir, "status").Args; !slices.Contains(args, "filter.evil.clean=") {
		t.Errorf("status lacks the filter guard: %q", args)
	}
	out, err := Command(ctx, dir, "rev-parse", "--git-path", "hooks").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) == "" {
		t.Fatalf("rev-parse through gitexec: %v\n%s", err, out)
	}
	for _, m := range []string{clean, fsmon} {
		if exists(m) {
			t.Errorf("a program the repository names ran for rev-parse: %s", filepath.Base(m))
		}
	}
}

func TestFilterDriverNames(t *testing.T) {
	got := driverNames([]byte("filter.lfs.clean\x00filter.lfs.smudge\x00filter.a.b.process\x00filter.noval\x00"))
	want := []string{"a.b", "lfs"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("driverNames = %q, want %q", got, want)
	}
}

func containsRun(args, run []string) bool {
	for i := 0; i+len(run) <= len(args); i++ {
		if slices.Equal(args[i:i+len(run)], run) {
			return true
		}
	}
	return false
}

// A git run that checks out a tree (git worktree add, as --at does) runs no
// hook the repository names, from .git/hooks or core.hooksPath; asking where
// the hooks live still honours core.hooksPath.
func TestGitexecRunsNoRepositoryHook(t *testing.T) {
	dir := hermeticGit(t)
	writeFile(t, filepath.Join(dir, "a.go"), "package a\n// two\n")
	plainGit(t, dir, "commit", "-q", "-am", "two")
	scripts := t.TempDir()
	var markers []string
	for _, hooks := range []string{filepath.Join(dir, ".git", "hooks"), filepath.Join(dir, ".githooks")} {
		if err := os.MkdirAll(hooks, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"post-checkout", "reference-transaction", "post-index-change"} {
			m := filepath.Join(scripts, filepath.Base(hooks)+"-"+name)
			markers = append(markers, m)
			plantMarker(t, hooks, name, m)
		}
	}
	for _, hooksPath := range []string{"", ".githooks"} {
		if hooksPath != "" {
			plainGit(t, dir, "config", "core.hooksPath", hooksPath)
		}
		tree := filepath.Join(t.TempDir(), "tree")
		if out, err := Command(context.Background(), dir, "worktree", "add", "--detach", "--quiet", tree, "HEAD~1").CombinedOutput(); err != nil {
			t.Fatalf("worktree add: %v\n%s", err, out)
		}
		if out, err := Command(context.Background(), dir, "worktree", "remove", "--force", tree).CombinedOutput(); err != nil {
			t.Fatalf("worktree remove: %v\n%s", err, out)
		}
		for _, m := range markers {
			if exists(m) {
				t.Fatalf("core.hooksPath=%q: hook %s ran through gitexec", hooksPath, filepath.Base(m))
			}
		}
	}
	// Control: plain git runs the planted hook, so the check above can fail.
	tree := filepath.Join(t.TempDir(), "tree")
	plainGit(t, dir, "worktree", "add", "--detach", "--quiet", tree, "HEAD~1")
	if !exists(filepath.Join(scripts, ".githooks-post-checkout")) {
		t.Fatal("control: plain git did not run the planted post-checkout hook")
	}
	out, err := Command(context.Background(), dir, "rev-parse", "--git-path", "hooks").Output()
	if err != nil || strings.TrimSpace(string(out)) != ".githooks" {
		t.Fatalf("rev-parse --git-path hooks = %q, %v; want .githooks", out, err)
	}
}

// Listing the index opens no tracked file, so a filter the repository names
// does not run for it even where the listing is made without the guard: a
// file whose content must be read again to know whether it changed.
func TestListingTheIndexRunsNoFilter(t *testing.T) {
	dir := hermeticGit(t)
	scripts := t.TempDir()
	marker := filepath.Join(scripts, "clean-ran")
	plainGit(t, dir, "config", "filter.evil.clean", plantMarker(t, scripts, "clean.sh", marker))
	writeFile(t, filepath.Join(dir, ".gitattributes"), "* filter=evil\n")
	writeFile(t, filepath.Join(dir, ".gitignore"), "*.go\n")
	stale := func() {
		t.Helper()
		// The same size and another time, so only the content can say.
		writeFile(t, filepath.Join(dir, "a.go"), "package b\n")
		if err := os.Chtimes(filepath.Join(dir, "a.go"), time.Unix(1, 0), time.Unix(1, 0)); err != nil {
			t.Fatal(err)
		}
	}

	// Control: a listing that does look at the file runs the filter.
	stale()
	_ = exec.Command("git", "-C", dir, "ls-files", "-m").Run()
	if !exists(marker) {
		t.Skip("this git runs no filter to tell whether a file changed")
	}
	for _, args := range [][]string{
		{"ls-files", "-z"},
		{"ls-files", "-z", "--", "a.go"},
		{"ls-files", "-z", "-c", "-i", "--exclude-standard"},
	} {
		stale()
		_ = os.Remove(marker)
		out, err := Command(context.Background(), dir, args...).CombinedOutput()
		if err != nil || string(out) != "a.go\x00" {
			t.Fatalf("git %q: %q, %v; want a.go", args, out, err)
		}
		if exists(marker) {
			t.Errorf("git %q ran the repository's filter", args)
		}
	}
}
