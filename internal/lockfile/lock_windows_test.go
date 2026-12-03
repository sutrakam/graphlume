//go:build windows

package lockfile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A held lock must survive a rename of its file and the file must be
// removable by its holder: internal/ticket renames a locked file into place.
func TestHeldLockFileCanBeRenamedAndRemoved(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.new"), filepath.Join(dir, "a.ticket")
	l, err := TryLock(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(a, b); err != nil {
		t.Fatalf("rename of a locked file: %v", err)
	}
	if _, err := TryLock(b); !errors.Is(err, ErrLocked) {
		t.Fatalf("lock did not follow the rename: %v", err)
	}
	if err := os.Remove(b); err != nil {
		t.Fatalf("remove of a locked file: %v", err)
	}
	if err := l.Unlock(); err != nil {
		t.Fatal(err)
	}
}
