package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestUserDirIs0700 checks that ~/.graphlume, which holds the index-trust
// key, the registry and the network ledger, is private to its owner: created
// 0700, and tightened to 0700 when an earlier build left it group-readable.
func TestUserDirIs0700(t *testing.T) {
	parallelTest(t)
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits")
	}
	home := t.TempDir()
	dir, err := ensureUserDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, IndexDir); dir != want {
		t.Fatalf("dir = %s, want %s", dir, want)
	}
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("new dir mode = %v (err %v), want 0700", fi.Mode().Perm(), err)
	}

	old := t.TempDir()
	pre := filepath.Join(old, IndexDir)
	if err := os.Mkdir(pre, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pre, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureUserDir(old); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(pre); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("existing 0750 dir mode = %v (err %v), want 0700", fi.Mode().Perm(), err)
	}
}
