package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Deciding whether an index directory is read-only must not write to it.
// The old probe created and removed a file, which moves the directory's mtime.
func TestReadOnlyLocationDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "index.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(dir, past, past); err != nil {
		t.Fatal(err)
	}
	if readOnlyLocation(path) {
		t.Fatal("a writable temp directory reported read-only")
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !fi.ModTime().Equal(past) {
		t.Fatalf("readOnlyLocation wrote to the directory (mtime %s, was %s)", fi.ModTime(), past)
	}
}

func TestReadOnlyLocationSeesAnUnwritableDirectory(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory modes do not bind here")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "index.db")
	if err := os.WriteFile(path, nil, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if !readOnlyLocation(path) {
		t.Fatal("a chmod 555 directory reported writable")
	}
}
