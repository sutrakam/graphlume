package safefile

import (
	"os"
	"path/filepath"
	"testing"
)

// TestWriteAtomicSyncsFileAndDir: the temp file's data reaches the disk
// before the rename, and the directory entry after it, so a power loss
// leaves either the old file or the new one, never an empty one.
func TestWriteAtomicSyncsFileAndDir(t *testing.T) {
	var synced []string
	restore := setSyncHookForTest(func(name string) { synced = append(synced, filepath.Base(name)) })
	defer restore()
	dir := t.TempDir()
	if err := WriteAtomic(filepath.Join(dir, "config.yml"), []byte("a: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(synced) != 2 {
		t.Fatalf("want file and dir synced, got %v", synced)
	}
	if synced[1] != filepath.Base(dir) {
		t.Fatalf("second sync must be the directory, got %v", synced)
	}
	got, err := os.ReadFile(filepath.Join(dir, "config.yml"))
	if err != nil || string(got) != "a: 1\n" {
		t.Fatalf("content = %q, %v", got, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temp file left behind: %v", entries)
	}
}

// TestWriteAtomicKeepsPerm: the file is created with perm.
func TestWriteAtomicKeepsPerm(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yml")
	if err := WriteAtomic(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Fatalf("perm = %v; want 0600", fi.Mode().Perm())
	}
}
