package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/autorun"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// selfHealIndex is what a background writer (a hook's auto-index, a watcher)
// does when an update failed because the index file is damaged: nobody is at
// a terminal to run 'graphlume init', so it does what init does. The damaged
// file, with its WAL and shared-memory files, is moved to a dated backup
// beside it (nothing is deleted), a self-heal record is written for status,
// and the caller builds a new index.
//
// It does this at most once per autorun.SelfHealInterval: a file that keeps
// going bad is left failing, and status reports the failure. It returns the
// line describing what was done, or "" when nothing was (cause is not
// corruption, the daily self-heal is spent, or the file reads fine after
// all); logf hears why.
func selfHealIndex(ctx context.Context, g *Global, dbPath string, cause error, now time.Time, logf func(string, ...any)) string {
	if !store.IsCorrupt(cause) {
		return ""
	}
	metaDir := filepath.Dir(dbPath)
	if !autorun.SelfHealDue(metaDir, now) {
		last := ""
		if h := autorun.ReadSelfHeal(metaDir); h != nil {
			last = " (last at " + h.At + ")"
		}
		logf("the index is damaged, and it was already set aside and rebuilt within the last %s%s; "+
			"not again — run 'graphlume init' to move it aside and rebuild, and check the disk", autorun.SelfHealInterval, last)
		return ""
	}
	moved, err := setAsideIfCorrupt(ctx, dbPath)
	if err != nil {
		logf("the index is damaged, and setting it aside failed: %v", err)
		return ""
	}
	if moved == "" {
		return ""
	}
	// A new, empty index takes its place, as init leaves one, so the
	// caller's build has a file to fill.
	db, err := openWritable(ctx, g, dbPath)
	if err != nil {
		logf("the damaged index was moved to %s, and creating a new one failed: %v", moved, err)
		return ""
	}
	_ = db.Close()
	why := cause
	var corrupt *store.ErrCorrupt
	if errors.As(cause, &corrupt) && corrupt.Cause != nil {
		why = corrupt.Cause
	}
	line := fmt.Sprintf("self-healed: %s was damaged (%v); it was moved to %s and a new index is built in its place",
		filepath.Base(dbPath), why, filepath.Base(moved))
	_ = autorun.WriteSelfHeal(metaDir, now, line)
	logf("%s", line)
	return line
}
