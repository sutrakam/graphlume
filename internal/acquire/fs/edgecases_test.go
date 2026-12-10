package fs

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// TestWalkEndsOnASymlinkLoop: a directory link pointing back up the tree
// (a/b -> a) must not walk forever, and a broken link is skipped.
func TestWalkEndsOnASymlinkLoop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	t.Parallel()
	root := t.TempDir()
	writeTree(t, root, map[string]string{"a/x.go": "package a\n"})
	if err := os.Symlink(filepath.Join(root, "a"), filepath.Join(root, "a", "loop")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "missing"), filepath.Join(root, "a", "broken.go")); err != nil {
		t.Fatal(err)
	}
	done := make(chan []Discovered, 1)
	go func() { done <- walkTree(t, root, minimalCfg()) }()
	select {
	case got := <-done:
		n := 0
		for _, d := range got {
			if filepath.Base(d.Path) == "x.go" && !d.Skipped {
				n++
			}
		}
		if n != 1 {
			t.Errorf("x.go indexed %d times through the loop, want once: %+v", n, got)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the walk did not end on a symbolic-link loop")
	}
}

// TestWalkAdmitsUTF16WithAMarkAndRefusesNULsWithout: a UTF-16 file with a
// byte order mark is text (it is decoded where it is parsed, with positions
// mapped back); NUL bytes without a mark are still binary, as before.
func TestWalkAdmitsUTF16WithAMarkAndRefusesNULsWithout(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	utf16 := []byte{0xFF, 0xFE}
	for _, r := range "package main\nfunc main() {}\n" {
		utf16 = append(utf16, byte(r), 0)
	}
	if err := os.WriteFile(filepath.Join(root, "wide.go"), utf16, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "nomark.go"), utf16[2:], 0o644); err != nil {
		t.Fatal(err)
	}
	got := walkTree(t, root, minimalCfg())
	d, ok := lookup(got, "wide.go")
	if !ok || d.Skipped {
		t.Errorf("wide.go: %+v, want admitted as text", d)
	}
	d, ok = lookup(got, "nomark.go")
	if !ok || !d.Skipped || d.SkipReason != SkipBinary {
		t.Errorf("nomark.go: %+v, want skipped as binary", d)
	}
}
