package observe

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A watcher or server that stops writes its last snapshot and then never
// writes into that index directory again: a trailing flush scheduled before
// the stop (FlushSnapshot is what its timer runs) finds nothing to write.
// Before, a flush landed after the watcher had returned, in a directory its
// owner was already removing.
func TestStopSnapshotEndsWritesIntoTheDirectory(t *testing.T) {
	dir := t.TempDir()
	m := NewServeMetrics()
	m.SnapshotInto(dir)
	m.WatchUpdate("app", 10*time.Millisecond)
	m.WatchUpdate("app", 10*time.Millisecond) // within snapshotEvery: a trailing flush is pending

	m.StopSnapshot(dir)
	path := filepath.Join(dir, SnapshotFile)
	if _, ok, err := ReadSnapshot(dir); err != nil || !ok {
		t.Fatalf("no last snapshot on stop: ok=%v err=%v", ok, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := m.FlushSnapshot(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a flush after StopSnapshot wrote into the stopped directory: %v", err)
	}
}

// Stopping a directory that is no longer the snapshot's leaves the current
// one alone: the process moved on to another index.
func TestStopSnapshotOfAnotherDirectoryKeepsTheCurrentOne(t *testing.T) {
	old, cur := t.TempDir(), t.TempDir()
	m := NewServeMetrics()
	m.SnapshotInto(old)
	m.SnapshotInto(cur)
	m.StopSnapshot(old)
	if err := m.FlushSnapshot(); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := ReadSnapshot(cur); !ok {
		t.Error("stopping an earlier directory turned off the current one's snapshot")
	}
	if _, ok, _ := ReadSnapshot(old); ok {
		t.Error("stopping an earlier directory wrote into it")
	}
}
