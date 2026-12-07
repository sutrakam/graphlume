//go:build !windows

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestInitRefusesALinkedIndexDirectory: a repository can commit .graphlume
// as a link (git add of a symlink). init created the directory's .gitignore,
// reindex.lock and index.db through it, outside the repository.
func TestInitRefusesALinkedIndexDirectory(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeFiles(t, root, map[string]string{"a.go": "package a\n"})
	if err := os.Symlink(outside, filepath.Join(root, IndexDir)); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "init")
	if err == nil {
		t.Fatalf("init through a linked .graphlume succeeded:\n%s", out)
	}
	if !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("init = %v; want the link named", err)
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		t.Fatalf("commands wrote outside the repository: %v", names)
	}
}

// TestCommandsRefuseAnIndexThroughALink: an index reached through a linked
// .graphlume is neither read nor written, wherever the link points.
func TestCommandsRefuseAnIndexThroughALink(t *testing.T) {
	built := t.TempDir()
	writeFiles(t, built, map[string]string{"a.go": "package a\nfunc A() {}\n"})
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, built, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"a.go": "package a\nfunc A() {}\n"})
	if err := os.Symlink(filepath.Join(built, IndexDir), filepath.Join(root, IndexDir)); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"index"}, {"search", "A"}, {"symbol", "A"}, {"init"}} {
		out, err := run(t, root, args...)
		if err == nil {
			t.Errorf("%v through a linked .graphlume succeeded:\n%s", args, out)
			continue
		}
		if !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("%v = %v; want the link named", args, err)
		}
	}
}

// TestWriteIfAbsentRefusesALink: .graphlume/.gitignore committed as a link,
// dangling or not, is not written through.
func TestWriteIfAbsentRefusesALink(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	target := filepath.Join(outside, "victim")
	if err := os.Symlink(target, filepath.Join(dir, ".gitignore")); err != nil {
		t.Fatal(err)
	}
	if err := writeIfAbsent(filepath.Join(dir, ".gitignore"), "*\n"); err == nil {
		t.Fatal("writeIfAbsent wrote through a dangling link")
	}
	if _, err := os.Lstat(target); err == nil {
		t.Fatal("writeIfAbsent created the link's target")
	}
	// A regular file is left as it is, and a missing one is created 0600.
	if err := writeIfAbsent(filepath.Join(dir, "new"), "x\n"); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "new")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	if err := writeIfAbsent(filepath.Join(dir, "new"), "y\n"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "new")); string(b) != "x\n" {
		t.Fatalf("an existing file was rewritten: %q", b)
	}
}
