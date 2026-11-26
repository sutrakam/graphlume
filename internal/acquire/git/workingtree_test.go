package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// TestPorcelainFirstLineKept: the first record's leading space is part of
// its status code. Trimming the whole output and slicing at [3:] turned
// " M foo.go" into "oo.go".
func TestPorcelainFirstLineKept(t *testing.T) {
	out := []byte(" M foo.go\x00?? new file.go\x00R  b.go\x00a.go\x00 D gone.go\x00")
	got := ParsePorcelainZ(out)
	want := []StatusEntry{
		{X: ' ', Y: 'M', Path: "foo.go"},
		{X: '?', Y: '?', Path: "new file.go"},
		{X: 'R', Y: ' ', Path: "b.go", OrigPath: "a.go"},
		{X: ' ', Y: 'D', Path: "gone.go"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParsePorcelainZ =\n%+v\nwant\n%+v", got, want)
	}
	if !got[1].Untracked() || !got[3].Deleted() || got[0].Untracked() {
		t.Fatal("Untracked/Deleted misread the status codes")
	}
}

// Against a real repository: the first modified file comes back whole.
func TestWorkingTreeStatusOnARealRepository(t *testing.T) {
	if gitBinary() == "" {
		t.Skip("no git binary")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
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
	run("init", "-q")
	write("alpha.go", "package a\n")
	write("beta.go", "package a\n")
	run("add", ".")
	run("commit", "-q", "-m", "init")
	write("alpha.go", "package a\n\nfunc F() {}\n")
	write("gamma.go", "package a\n")

	entries, raw, err := WorkingTreeStatus(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 || len(entries) != 2 {
		t.Fatalf("entries = %+v, want alpha.go modified and gamma.go untracked", entries)
	}
	if entries[0].Path != "alpha.go" || entries[0].Y != 'M' {
		t.Fatalf("first entry = %+v, want alpha.go modified", entries[0])
	}
	if !entries[1].Untracked() || entries[1].Path != "gamma.go" {
		t.Fatalf("second entry = %+v, want gamma.go untracked", entries[1])
	}

	diff, err := WorkingTreeDiff(context.Background(), dir, "HEAD")
	if err != nil || len(diff) == 0 {
		t.Fatalf("WorkingTreeDiff: %v, %d bytes", err, len(diff))
	}
	if _, err := WorkingTreeDiff(context.Background(), dir, "--output=/tmp/x"); err == nil {
		t.Fatal("a base that is an option was passed to git")
	}
	if sha, err := RevParse(context.Background(), dir, "HEAD"); err != nil || len(sha) != 40 {
		t.Fatalf("RevParse HEAD = %q, %v", sha, err)
	}
	if _, err := RevParse(context.Background(), dir, "no-such-ref"); err == nil {
		t.Fatal("RevParse resolved a revision that does not exist")
	}
}

func FuzzParsePorcelainZ(f *testing.F) {
	f.Add([]byte(" M foo.go\x00?? x\x00R  b\x00a\x00"))
	f.Add([]byte("R  only-new\x00"))
	f.Add([]byte{0, 0, 0})
	f.Fuzz(func(t *testing.T, in []byte) {
		for _, e := range ParsePorcelainZ(in) {
			if e.Path == "" {
				t.Fatalf("empty path from %q", in)
			}
		}
	})
}
