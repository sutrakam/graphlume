package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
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

	// BlobsAt reads committed bytes, not the working tree's, and leaves out
	// what the revision does not hold.
	blobs, err := BlobsAt(context.Background(), dir, "HEAD", []string{"alpha.go", "gamma.go", "beta.go", "a\nb"})
	if err != nil {
		t.Fatalf("BlobsAt: %v", err)
	}
	want := map[string][]byte{"alpha.go": []byte("package a\n"), "beta.go": []byte("package a\n")}
	if !reflect.DeepEqual(blobs, want) {
		t.Fatalf("BlobsAt = %q, want %q", blobs, want)
	}
	if _, err := BlobsAt(context.Background(), dir, "--output=/tmp/x", []string{"alpha.go"}); err == nil {
		t.Fatal("a revision that is an option was passed to git")
	}
}

// TestChangedFilesNamesEachNewFile: a new file in a new directory is
// listed as itself, not as the directory (which names no file), and a
// rename lists both sides.
func TestChangedFilesNamesEachNewFile(t *testing.T) {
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
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q")
	write("alpha.go", "package a\n")
	write("old.go", "package a\n\nfunc Old() {}\n")
	run("add", ".")
	run("commit", "-q", "-m", "init")
	write("alpha.go", "package a\n\nfunc F() {}\n")
	write("api/v2/handler.go", "package v2\n")
	run("mv", "old.go", "renamed.go")

	got, err := ChangedFiles(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(got)
	if want := []string{"alpha.go", "api/v2/handler.go", "old.go", "renamed.go"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ChangedFiles = %q, want %q", got, want)
	}
}

func TestParseCatFileBatch(t *testing.T) {
	raw := []byte("aaa blob 3\nx\ny\nHEAD:gone missing\nbbb blob 0\n\n")
	got, err := parseCatFileBatch(raw, []string{"one", "gone", "empty"})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string][]byte{"one": []byte("x\ny"), "empty": {}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("parseCatFileBatch = %q, want %q", got, want)
	}
	if _, err := parseCatFileBatch([]byte("aaa blob 99\nshort\n"), []string{"p"}); err == nil {
		t.Fatal("a record shorter than its size was accepted")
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

// A batch asks git for each path by commit id, not by the name of the
// revision: git opens the ref files again for every line that names one, which
// took minutes for the 4,800 files of a long branch.
func TestBlobsAtResolvesTheRevisionOnce(t *testing.T) {
	if gitBinary() == "" {
		t.Skip("no git binary")
	}
	ctx, dir := context.Background(), t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "add", "a.go")
	gitRun(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "one")
	id, err := RevParse(ctx, dir, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	for _, rev := range []string{"HEAD", "main", id} {
		if got := commitOnce(ctx, dir, rev); got != id {
			t.Errorf("commitOnce(%q) = %q, want %s", rev, got, id)
		}
		if got, err := BlobsAt(ctx, dir, rev, []string{"a.go", "none.go"}); err != nil || len(got) != 1 || string(got["a.go"]) != "one\n" {
			t.Errorf("BlobsAt(%q) = %q, %v", rev, got, err)
		}
	}
	// What is no commit is left to git to refuse, and "" is the index.
	if got := commitOnce(ctx, dir, ""); got != "" {
		t.Errorf("commitOnce of the index = %q", got)
	}
	if got, err := BlobsAt(ctx, dir, "nosuchref", []string{"a.go"}); err != nil || len(got) != 0 {
		t.Errorf("BlobsAt an unknown revision = %q, %v", got, err)
	}
}
