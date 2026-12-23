package instrfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func symlinkOrFatal(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink %s -> %s: %v", link, target, err)
	}
}

func openTree(t *testing.T, dir string) *Tree {
	t.Helper()
	tr, err := OpenTree(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	return tr
}

func wantRefusal(t *testing.T, err error, reason Reason) {
	t.Helper()
	if r, ok := IsRefusal(err); !ok || r.Reason != reason {
		t.Fatalf("got %v, want a %q refusal", err, reason)
	}
}

func TestReadRefusesLinksAndLinkedDirectories(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	_ = os.WriteFile(filepath.Join(out, "victim.md"), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(out, "copilot-instructions.md"), []byte("x"), 0o600)
	symlinkOrFatal(t, filepath.Join(out, "victim.md"), filepath.Join(dir, "CLAUDE.md"))
	symlinkOrFatal(t, out, filepath.Join(dir, ".github"))
	tr := openTree(t, dir)
	_, err := tr.Read("CLAUDE.md")
	wantRefusal(t, err, ReasonSymlink)
	_, err = tr.Read(".github/copilot-instructions.md")
	wantRefusal(t, err, ReasonLinkedDir)
	_, err = tr.IsDir(".github")
	wantRefusal(t, err, ReasonLinkedDir)
}

func TestWriteRefusesHardLinkedAndReadOnlyFiles(t *testing.T) {
	dir := t.TempDir()
	shared := filepath.Join(t.TempDir(), "shared")
	_ = os.WriteFile(shared, []byte("shared\n"), 0o600)
	if err := os.Link(shared, filepath.Join(dir, ".cursorrules")); err != nil {
		t.Fatal(err)
	}
	ro := filepath.Join(dir, "CLAUDE.md")
	_ = os.WriteFile(ro, []byte("mine\n"), 0o600)
	_ = os.Chmod(ro, 0o444)
	t.Cleanup(func() { _ = os.Chmod(ro, 0o600) })
	tr := openTree(t, dir)
	for rel, reason := range map[string]Reason{".cursorrules": ReasonHardlink, "CLAUDE.md": ReasonReadOnly} {
		f, err := tr.Read(rel)
		if err != nil {
			t.Fatalf("%s: reading is allowed: %v", rel, err)
		}
		wantRefusal(t, tr.Write(f, []byte("changed\n")), reason)
		wantRefusal(t, tr.Remove(f), reason)
	}
	if b, _ := os.ReadFile(shared); string(b) != "shared\n" {
		t.Errorf("hard-linked file changed: %q", b)
	}
	if b, _ := os.ReadFile(ro); string(b) != "mine\n" {
		t.Errorf("read-only file changed: %q", b)
	}
}

func TestWriteKeepsModeAndLeavesNothingBehind(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "AGENTS.md")
	_ = os.WriteFile(p, []byte("old\n"), 0o600)
	_ = os.Chmod(p, 0o640)
	before, _ := os.Stat(p)
	tr := openTree(t, dir)
	f, err := tr.Read("AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Write(f, []byte("new\n")); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(p)
	got, _ := os.ReadFile(p)
	entries, _ := os.ReadDir(dir)
	if string(got) != "new\n" || after.Mode() != before.Mode() || len(entries) != 1 {
		t.Errorf("content %q mode %v (was %v), %d entries", got, after.Mode(), before.Mode(), len(entries))
	}
}

func TestWriteRefusesAFileReplacedAfterItWasRead(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "AGENTS.md")
	_ = os.WriteFile(p, []byte("old\n"), 0o600)
	tr := openTree(t, dir)
	f, err := tr.Read("AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other")
	_ = os.WriteFile(other, []byte("swapped\n"), 0o600)
	if err := os.Rename(other, p); err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, tr.Write(f, []byte("new\n")), ReasonChanged)
	if b, _ := os.ReadFile(p); string(b) != "swapped\n" {
		t.Errorf("content %q", b)
	}
}

func TestOversizedFilesAreRefused(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "big.md"), []byte(strings.Repeat("x", MaxFileBytes+1)), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "small.md"), []byte("x"), 0o600)
	tr := openTree(t, dir)
	_, err := tr.Read("big.md")
	wantRefusal(t, err, ReasonOversized)
	f, err := tr.Read("small.md")
	if err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, tr.Write(f, make([]byte, MaxFileBytes+1)), ReasonOversized)
}

func TestCreateNeverReplaces(t *testing.T) {
	dir := t.TempDir()
	tr := openTree(t, dir)
	if err := tr.Create("sub/new.md", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := tr.Create("sub/new.md", []byte("y")); !errors.Is(err, fs.ErrExist) {
		t.Errorf("second Create: %v, want fs.ErrExist", err)
	}
	absent := filepath.Join(t.TempDir(), "absent.md")
	symlinkOrFatal(t, absent, filepath.Join(dir, "link.md"))
	if err := tr.Create("link.md", []byte("y")); err == nil {
		t.Error("Create wrote through a dangling link")
	}
	if _, err := os.Lstat(absent); err == nil {
		t.Error("the link's target was created")
	}
}

func TestNamesThatLeaveTheTreeAreRefused(t *testing.T) {
	tr := openTree(t, t.TempDir())
	for _, rel := range []string{"", "../x.md", "/etc/passwd", "a/../../x", `a\b.md`, "C:x.md", "a//b", "./a", "CLAUDE.md:stream"} {
		_, err := tr.Read(rel)
		wantRefusal(t, err, ReasonOutside)
	}
}
