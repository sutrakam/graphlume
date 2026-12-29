// Package indexhealth says what the index is doing right now: ready,
// catching up, being built, or stuck. It reads the files the indexer leaves
// beside the index and the queue counts its caller supplies, so it is cheap
// enough for every status call and every MCP answer, and it never writes.
package indexhealth

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"

	afs "github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/autorun"
)

// The files the indexer keeps beside the index.
const (
	PendingFile = "reindex.pending"
	LockFile    = "reindex.lock"
)

// StuckAfter is how long work may sit with nothing running before the index
// is called stuck.
const StuckAfter = 15 * time.Minute

// The states.
const (
	StateReady      = "ready"
	StateDraining   = "draining"
	StateRebuilding = "rebuilding"
	StateStuck      = "stuck"
)

// Queue is the resolve queue of the committed run: files selected and not yet
// re-resolved, and whether a run-wide pass (the Go type check) is owed.
type Queue struct {
	Files     int64
	TypesOwed bool
	// Pending is how many changed files an incremental pass found and has not applied (registry.PendingChangeCount): non-zero while a pass is part way, even before it records an outcome.
	Pending int64
}

// Health is the index's state and the numbers behind it.
type Health struct {
	State          string `json:"state"`
	RemainingFiles int64  `json:"remaining_files,omitempty"`
	QueueDepth     int64  `json:"queue_depth,omitempty"`
	PendingFiles   int64  `json:"pending_files,omitempty"`
	TypesOwed      bool   `json:"types_owed,omitempty"`
	PendingTrigger bool   `json:"pending_trigger,omitempty"`
	LockHeld       bool   `json:"lock_held,omitempty"`
	WALBytes       int64  `json:"wal_bytes,omitempty"`
	LastOutcome    string `json:"last_outcome,omitempty"`
	LastPassAt     string `json:"last_pass_at,omitempty"`
	// Why is one sentence for a person when the state is not ready.
	Why string `json:"why,omitempty"`
}

// Read reports the health of the index whose files are in metaDir and whose
// database is dbPath. committed says whether a committed run exists.
func Read(metaDir, dbPath string, committed bool, q Queue, now time.Time) Health {
	h := Health{QueueDepth: q.Files, TypesOwed: q.TypesOwed, PendingFiles: q.Pending}
	_, err := os.Stat(filepath.Join(metaDir, PendingFile))
	h.PendingTrigger = err == nil
	h.LockHeld = lockHeld(filepath.Join(metaDir, LockFile))
	if fi, err := os.Stat(dbPath + "-wal"); err == nil {
		h.WALBytes = fi.Size()
	}

	last := autorun.Read(metaDir)
	var lastAt time.Time
	if last != nil {
		if t, err := time.Parse(time.RFC3339, last.At); err == nil {
			lastAt = t.Add(time.Duration(last.DurationMS) * time.Millisecond)
			h.LastPassAt = lastAt.UTC().Format(time.RFC3339)
		}
		switch {
		case last.OK:
			h.LastOutcome = "ok"
		case last.Partial:
			h.LastOutcome = "partial"
			if q.Pending == 0 {
				h.RemainingFiles += last.Remaining
			}
		case last.Error != "":
			h.LastOutcome = "failed"
		}
	}
	h.RemainingFiles += h.QueueDepth + h.PendingFiles

	work := h.QueueDepth > 0 || h.TypesOwed || h.PendingTrigger || h.LastOutcome == "partial" || h.PendingFiles > 0
	switch {
	case !committed && h.LockHeld:
		h.State, h.Why = StateRebuilding, "the first index is being built"
	case h.LastOutcome == "failed":
		h.State, h.Why = StateStuck, "the last background index failed: "+last.Error+"; run graphlume index to bring the index up to date"
	case work && !h.LockHeld && !lastAt.IsZero() && now.Sub(lastAt) > StuckAfter:
		h.State, h.Why = StateStuck, "work is left and no index has run for "+now.Sub(lastAt).Round(time.Minute).String()+"; run graphlume index"
	case work:
		h.State = StateDraining
		if h.PendingFiles > 0 {
			h.Why = "an update is part way: " + strconv.FormatInt(h.PendingFiles, 10) + " changed file(s) are not applied yet"
		} else {
			h.Why = "a background index is catching up with recent changes"
		}
	default:
		h.State = StateReady
	}
	return h
}

// lockHeld reports whether another process holds the index lock. It never
// creates the lock file: no file means nobody holds it.
func lockHeld(path string) bool {
	if _, err := os.Stat(path); err != nil {
		return false
	}
	l, err := afs.TryLock(path)
	if errors.Is(err, afs.ErrLocked) {
		return true
	}
	if err == nil {
		_ = l.Unlock()
	}
	return false
}
