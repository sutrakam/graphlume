package indexhealth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	afs "github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/autorun"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// lockFor holds reindex.lock as another process would, through the same
// flock the indexer uses.
func lockFor(t *testing.T, dir string) (release func()) {
	t.Helper()
	l, err := afs.TryLock(filepath.Join(dir, LockFile))
	if err != nil {
		t.Fatal(err)
	}
	return func() { _ = l.Unlock() }
}

func TestHealthStates(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	recent, old := now.Add(-time.Minute), now.Add(-time.Hour)
	db := func(dir string) string { return filepath.Join(dir, "index.db") }

	t.Run("ready", func(t *testing.T) {
		dir := t.TempDir()
		_ = autorun.WriteOutcome(dir, recent, time.Second, nil, 0)
		if h := Read(dir, db(dir), true, Queue{}, now); h.State != StateReady {
			t.Fatalf("%+v", h)
		}
	})
	t.Run("draining", func(t *testing.T) {
		dir := t.TempDir()
		_ = autorun.WriteOutcome(dir, recent, time.Second, nil, 12)
		h := Read(dir, db(dir), true, Queue{Files: 2, TypesOwed: true}, now)
		if h.State != StateDraining || h.QueueDepth != 2 || !h.TypesOwed || h.RemainingFiles != 14 || h.LastOutcome != "partial" {
			t.Fatalf("%+v", h)
		}
	})
	t.Run("draining without a status file", func(t *testing.T) {
		dir := t.TempDir()
		if h := Read(dir, db(dir), true, Queue{Files: 1}, now); h.State != StateDraining {
			t.Fatalf("%+v", h)
		}
	})
	t.Run("stuck after a while with work left", func(t *testing.T) {
		dir := t.TempDir()
		_ = autorun.WriteOutcome(dir, old, time.Second, nil, 3)
		if h := Read(dir, db(dir), true, Queue{}, now); h.State != StateStuck {
			t.Fatalf("%+v", h)
		}
	})
	t.Run("stuck after a failure", func(t *testing.T) {
		dir := t.TempDir()
		_ = autorun.WriteOutcome(dir, recent, time.Second, os.ErrPermission, 0)
		if h := Read(dir, db(dir), true, Queue{}, now); h.State != StateStuck || h.LastOutcome != "failed" {
			t.Fatalf("%+v", h)
		}
	})
	t.Run("rebuilding", func(t *testing.T) {
		dir := t.TempDir()
		defer lockFor(t, dir)()
		if h := Read(dir, db(dir), false, Queue{}, now); h.State != StateRebuilding || !h.LockHeld {
			t.Fatalf("%+v", h)
		}
	})
	t.Run("wal bytes", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "index.db-wal", "0123456789")
		if h := Read(dir, db(dir), true, Queue{}, now); h.WALBytes != 10 {
			t.Fatalf("%+v", h)
		}
	})
	t.Run("part way through a pass", func(t *testing.T) {
		dir := t.TempDir()
		_ = autorun.WriteOutcome(dir, recent, time.Second, nil, 0)
		h := Read(dir, db(dir), true, Queue{Pending: 5}, now)
		if h.State != StateDraining || h.PendingFiles != 5 || h.RemainingFiles != 5 {
			t.Fatalf("%+v", h)
		}
		if !strings.Contains(h.Why, "5 changed file(s) are not applied yet") {
			t.Fatalf("why = %q", h.Why)
		}
	})
	t.Run("a partial outcome is not counted twice beside the pending set", func(t *testing.T) {
		dir := t.TempDir()
		_ = autorun.WriteOutcome(dir, recent, time.Second, nil, 4)
		if h := Read(dir, db(dir), true, Queue{Pending: 4, Files: 1}, now); h.RemainingFiles != 5 {
			t.Fatalf("%+v", h)
		}
	})
}
