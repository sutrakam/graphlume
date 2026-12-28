package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestOpenNamesPermissions: an index this user may not use failed with
// "unable to open database file (14)" or, at the first write, "attempt to
// write a readonly database (8)". Neither says to look at the permissions.
func TestOpenNamesPermissions(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("permission bits do not stop this user")
	}
	ctx := context.Background()
	build := func(t *testing.T) (dir, path string) {
		dir = filepath.Join(t.TempDir(), "ix")
		path = filepath.Join(dir, "index.db")
		db, err := Open(ctx, Options{Path: path})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Migrate(ctx, db.Writer(), time.Now().Unix); err != nil {
			t.Fatal(err)
		}
		_ = db.Close()
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // G302: a test directory, made removable again
		return dir, path
	}
	for _, tc := range []struct {
		name      string
		file, dir os.FileMode
		readOnly  bool
		want      string // "" when the open must work
	}{
		{"file not readable", 0o000, 0o700, true, "cannot be read"},
		{"folder not searchable", 0o600, 0o000, true, "cannot be read"},
		{"file not writable", 0o400, 0o700, false, "cannot be written"},
		{"file not writable, only read", 0o400, 0o700, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, path := build(t)
			if err := os.Chmod(path, tc.file); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, tc.dir); err != nil {
				t.Fatal(err)
			}
			db, err := Open(ctx, Options{Path: path, ReadOnly: tc.readOnly})
			if db != nil {
				_ = db.Close()
			}
			if tc.want == "" {
				if err != nil {
					t.Fatalf("Open = %v", err)
				}
				return
			}
			var ae *ErrAccess
			if !errors.As(err, &ae) || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "check the owner and permissions") {
				t.Fatalf("Open = %v; want the permissions named", err)
			}
		})
	}
	// Any other failure keeps its own words.
	other := errors.New("disk on fire")
	if got := explainAccess(filepath.Join(t.TempDir(), "index.db"), true, other); got != other { //nolint:errorlint // the same error, not one that wraps it
		t.Errorf("explainAccess changed an unrelated error to %v", got)
	}
	if _, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "none.db"), ReadOnly: true}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing index = %v; want ErrNotExist", err)
	}
}
