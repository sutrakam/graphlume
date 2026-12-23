//go:build unix

package fs

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// walkWithin runs the walk and fails, rather than hangs, if it does not end.
func walkWithin(t *testing.T, root string) []Discovered {
	t.Helper()
	done := make(chan []Discovered, 1)
	go func() { done <- walkTree(t, root, minimalCfg()) }()
	select {
	case got := <-done:
		return got
	case <-time.After(10 * time.Second):
		t.Fatal("the walk did not end")
		return nil
	}
}

// TestWalkIgnoresAGitignoreLinkedOutsideTheRoot: a .gitignore that is a
// symbolic link is not read, so rules from outside the repository never
// shape what is indexed. git does not follow a linked .gitignore either.
func TestWalkIgnoresAGitignoreLinkedOutsideTheRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := t.TempDir()
	writeTree(t, root, map[string]string{"main.go": "package main\n"})
	if err := os.WriteFile(filepath.Join(outside, "rules"), []byte("*.go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "rules"), filepath.Join(root, ".gitignore")); err != nil {
		t.Fatal(err)
	}
	got := walkWithin(t, root)
	if d, ok := lookup(got, "main.go"); !ok || d.Skipped {
		t.Errorf("main.go: %+v (found %v), want indexed: the linked .gitignore must not be read", d, ok)
	}
}

// TestWalkDoesNotBlockOnAFIFOIgnoreFile: a FIFO named .gitignore has no
// writer; opening it for reading would block the walk for ever.
func TestWalkDoesNotBlockOnAFIFOIgnoreFile(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTree(t, root, map[string]string{"main.go": "package main\n", "sub/a.go": "package sub\n"})
	for _, p := range []string{".gitignore", "sub/.graphlumeignore"} {
		if err := syscall.Mkfifo(filepath.Join(root, filepath.FromSlash(p)), 0o644); err != nil {
			t.Skipf("mkfifo: %v", err)
		}
	}
	got := walkWithin(t, root)
	for _, p := range []string{"main.go", "sub/a.go"} {
		if d, ok := lookup(got, p); !ok || d.Skipped {
			t.Errorf("%s: %+v (found %v), want indexed", p, d, ok)
		}
	}
}

// TestFileReadersDoNotBlockOnAFIFO: a regular file swapped for a FIFO after
// the directory was listed is refused at open, not waited on.
func TestFileReadersDoNotBlockOnAFIFO(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "x.sql"), 0o644); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, _, err := hashFileHead(r, "x.sql", DefaultMaxFileSize, nil); err == nil {
			t.Error("hashFileHead read a FIFO")
		}
		if _, err := sniffFileHead(r, "x.sql", nil); err == nil {
			t.Error("sniffFileHead read a FIFO")
		}
		if headIsBinary(r, "x.sql") {
			t.Error("headIsBinary called a FIFO binary")
		}
		if sqlHeadIsData(r, "x.sql") {
			t.Error("sqlHeadIsData called a FIFO data")
		}
		if _, err := readCapped(r, "x.sql", maxIgnoreFileBytes); err == nil {
			t.Error("readCapped read a FIFO")
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a reader blocked on a FIFO")
	}
}
