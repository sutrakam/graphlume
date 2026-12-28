package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// TestParseNameStatusZ: renames and copies carry two paths, everything else
// one, and the score after R or C is not part of the status.
func TestParseNameStatusZ(t *testing.T) {
	out := []byte("M\x00a b.go\x00R087\x00old.go\x00new.go\x00A\x00added.go\x00D\x00gone.go\x00")
	got := parseNameStatusZ(out)
	want := []StatusEntry{
		{X: 'M', Y: ' ', Path: "a b.go"},
		{X: 'R', Y: ' ', Path: "new.go", OrigPath: "old.go"},
		{X: 'A', Y: ' ', Path: "added.go"},
		{X: 'D', Y: ' ', Path: "gone.go"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseNameStatusZ =\n%+v\nwant\n%+v", got, want)
	}
}

// TestChangedPathsAgainstHEADAndABase: with no base the change set is the
// working tree against HEAD, an untracked file inside a new directory listed
// by its own path; with a base it is everything since that revision,
// committed or not, untracked files included.
func TestChangedPathsAgainstHEADAndABase(t *testing.T) {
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
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("alpha.go", "package a\n")
	write("beta.go", "package a\n")
	git("add", ".")
	git("commit", "-q", "-m", "init")
	git("tag", "base")
	write("committed.go", "package a\n")
	git("add", ".")
	git("commit", "-q", "-m", "second")
	write("alpha.go", "package a\n\nfunc F() {}\n")
	write("pkg/new/gamma.go", "package a\n")

	ctx := context.Background()
	got, err := ChangedPaths(ctx, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if paths := entryPaths(got); !reflect.DeepEqual(paths, []string{"alpha.go", "pkg/new/gamma.go"}) {
		t.Fatalf("against HEAD = %v, want alpha.go and pkg/new/gamma.go", paths)
	}

	got, err = ChangedPaths(ctx, dir, "base")
	if err != nil {
		t.Fatal(err)
	}
	if paths := entryPaths(got); !reflect.DeepEqual(paths, []string{"alpha.go", "committed.go", "pkg/new/gamma.go"}) {
		t.Fatalf("against base = %v, want alpha.go, committed.go and pkg/new/gamma.go", paths)
	}

	if _, err := ChangedPaths(ctx, dir, "--output=/tmp/x"); err == nil {
		t.Fatal("a base that is an option was passed to git")
	}
}

func entryPaths(es []StatusEntry) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.Path)
	}
	return out
}

// With no tracked file edited the answer comes from HEAD, not from opening
// the files; it is the same change set, and an edit is still seen.
func TestChangedPathsOfACleanTree(t *testing.T) {
	if gitBinary() == "" {
		t.Skip("no git binary")
	}
	ctx, dir := context.Background(), t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	commit := func() {
		t.Helper()
		gitRun(t, dir, "add", "-A")
		gitRun(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "x")
	}
	body := "package a\n\nfunc One() {}\n\nfunc Two() {}\n\nfunc Three() {}\n"
	gitRun(t, dir, "init", "-q")
	write("old.go", body)
	write("gone.go", "package a\n\nvar gone = 1\n")
	write("same.go", "package a\n")
	commit()
	gitRun(t, dir, "tag", "base")
	for _, name := range []string{"old.go", "gone.go"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	write("new.go", body+"\nfunc Four() {}\n")
	commit()
	write("untracked.go", "package a\n")

	got, err := ChangedPaths(ctx, dir, "base")
	if err != nil {
		t.Fatal(err)
	}
	if paths := entryPaths(got); !reflect.DeepEqual(paths, []string{"gone.go", "new.go", "untracked.go"}) || got[1].OrigPath != "old.go" {
		t.Fatalf("clean tree against base = %+v", got)
	}
	write("same.go", "package a // edited\n")
	if got, err = ChangedPaths(ctx, dir, "base"); err != nil {
		t.Fatal(err)
	}
	if paths := entryPaths(got); !reflect.DeepEqual(paths, []string{"gone.go", "new.go", "same.go", "untracked.go"}) {
		t.Fatalf("an edit is missing from %v", paths)
	}
}
