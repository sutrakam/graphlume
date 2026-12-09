package cli

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
)

// The watcher's bulk rebuild takes the index's write lock for the whole
// pass: it waits for (and then gives up on) another writer, and while it runs
// no other writer can start.
func TestWatchBulkReindexHoldsTheIndexLock(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	lockPath := filepath.Join(t.TempDir(), "reindex.lock")

	other, err := fs.TryLock(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	ran := false
	err = bulkReindex(ctx, lockPath, 50*time.Millisecond, false, func() error { ran = true; return nil })
	if !errors.Is(err, fs.ErrLocked) || ran {
		t.Fatalf("with another writer holding the lock: err=%v ran=%v", err, ran)
	}
	_ = other.Unlock()

	err = bulkReindex(ctx, lockPath, time.Second, false, func() error {
		ran = true
		if l, lerr := fs.TryLock(lockPath); lerr == nil {
			_ = l.Unlock()
			t.Error("another writer could take the lock during the bulk pass")
		}
		return nil
	})
	if err != nil || !ran {
		t.Fatalf("with the lock free: err=%v ran=%v", err, ran)
	}
	l, err := fs.TryLock(lockPath)
	if err != nil {
		t.Fatalf("the lock was not released after the pass: %v", err)
	}
	_ = l.Unlock()
}
