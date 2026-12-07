//go:build !windows

package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOpenRefusesALinkedIndexDirectory: a repository can commit .graphlume
// as a link to any directory. Opening the index through it would create
// index.db, -wal and -shm there, outside the repository.
func TestOpenRefusesALinkedIndexDirectory(t *testing.T) {
	ctx := context.Background()
	repo, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(repo, ".graphlume")); err != nil {
		t.Fatal(err)
	}
	for _, ro := range []bool{false, true} {
		db, err := Open(ctx, Options{Path: filepath.Join(repo, ".graphlume", "index.db"), ReadOnly: ro})
		if err == nil {
			_ = db.Close()
			t.Fatalf("Open(ReadOnly=%v) through a linked directory succeeded", ro)
		}
		if !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("Open(ReadOnly=%v) = %v; want the link named", ro, err)
		}
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Fatalf("Open wrote %d entries outside the repository: %v", len(ents), ents)
	}
}

// TestOpenRefusesLinkedDatabaseFiles: the same for the database file and the
// files SQLite keeps beside it.
func TestOpenRefusesLinkedDatabaseFiles(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"index.db", "index.db-wal", "index.db-shm"} {
		t.Run(name, func(t *testing.T) {
			dir, outside := t.TempDir(), t.TempDir()
			target := filepath.Join(outside, "target")
			if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
			db, err := Open(ctx, Options{Path: filepath.Join(dir, "index.db")})
			if err == nil {
				_ = db.Close()
				t.Fatalf("Open with %s a link succeeded", name)
			}
			if !strings.Contains(err.Error(), "symbolic link") {
				t.Errorf("Open = %v; want the link named", err)
			}
			if _, err := os.Lstat(target); err == nil {
				t.Fatalf("Open created the link's target %s", target)
			}
		})
	}
}

// TestOpenCreatesPrivateFiles: the index is a map of private source code, so
// it and its -wal and -shm are created 0600, whatever the umask; an index
// left world-readable by an older build is tightened when opened for writing.
func TestOpenCreatesPrivateFiles(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "index.db")
	db, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(ctx, db.DB, func() int64 { return 1 }); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s has mode %v; want no group or other access", filepath.Base(p), fi.Mode().Perm())
		}
	}
	if fi, _ := os.Stat(filepath.Dir(path)); fi.Mode().Perm()&0o007 != 0 {
		t.Errorf("the index directory has mode %v; want no access for others", fi.Mode().Perm())
	}
	_ = db.Close()

	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Chmod(p, 0o644); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	db, err = Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if fi, _ := os.Stat(path); fi.Mode().Perm()&0o077 != 0 {
		t.Errorf("an existing 0644 index stayed %v after a writable open", fi.Mode().Perm())
	}
}
