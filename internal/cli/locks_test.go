package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
)

// TestDoctorLocksNamesTheHolder: "it seems stuck" starts with who holds what.
func TestDoctorLocksNamesTheHolder(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	seedIndex(t, dir)
	db := projectIndexPath(dir)
	free := inspectLocks(db)
	if free.Index.Held || free.Enrichment.Held {
		t.Fatalf("locks reported held on a quiet index: %+v", free)
	}
	unlock, err := lockIndex(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	held := inspectLocks(db)
	if !held.Index.Held || !strings.HasPrefix(held.Index.Holder, "pid ") {
		t.Fatalf("held lock not named: %+v", held.Index)
	}
	// Probing never takes a held lock.
	if _, err := fs.TryLock(filepath.Join(filepath.Dir(db), "reindex.lock")); err == nil {
		t.Error("the probe released or replaced the holder's lock")
	}
	var out bytes.Buffer
	writeLocks(&out, held)
	if !strings.Contains(out.String(), "held by pid") {
		t.Errorf("report:\n%s", out.String())
	}
}
