package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lease"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// TestFollowerHintsAndWaitsForTheStamp: a follower writes the hint and
// returns as soon as a stamp at or after it appears.
func TestFollowerHintsAndWaitsForTheStamp(t *testing.T) {
	r, root := newTestRefresher(t)
	meta := filepath.Join(root, ".graphlume")
	r.lease = lease.New(meta, time.Hour) // never run: stays a follower
	go func() {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if fi, err := os.Stat(filepath.Join(meta, "reindex.pending")); err == nil {
				_ = writeRefreshStamp(meta, fi.ModTime().Add(time.Millisecond))
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	r.Invalidate()
	start := time.Now()
	out := r.Refresh(context.Background())
	if out.Busy || out.Err != nil || out.Pending != 0 {
		t.Errorf("follower outcome %+v", out)
	}
	if d := time.Since(start); d > asyncEditWait {
		t.Errorf("follower waited %v", d)
	}
	if _, err := os.Stat(filepath.Join(meta, "reindex.lock")); err == nil {
		t.Error("a follower took reindex.lock")
	}
}

func TestLeaseIsOffOnNetworkFileSystems(t *testing.T) {
	if useWriterLease(`\\server\share\repo\.graphlume`, true) {
		t.Error("lease used on a UNC path")
	}
	if useWriterLease(t.TempDir(), false) {
		t.Error("lease used with the key off")
	}
	if _, network := store.NetworkFileSystem(t.TempDir()); network {
		t.Skip("temp dir is on a network file system")
	}
	if !useWriterLease(t.TempDir(), true) {
		t.Error("lease not used on a local directory with the key on")
	}
}
