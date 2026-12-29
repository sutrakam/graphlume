package cli

import (
	"errors"
	"fmt"

	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/autorun"
	"github.com/sutrakam/graphlume/internal/indexhealth"
)

// TestAWatcherUpdateClearsAFailedHookPass: status said "stuck" for hours over
// an index the watcher had since brought up to date.
func TestAWatcherUpdateClearsAFailedHookPass(t *testing.T) {
	meta := t.TempDir()
	state := func() string {
		return indexhealth.Read(meta, meta+"/index.db", true, indexhealth.Queue{}, time.Now()).State
	}
	if err := autorun.Write(meta, time.Now(), 5*time.Minute, errors.New("context deadline exceeded")); err != nil {
		t.Fatal(err)
	}
	if got := state(); got != indexhealth.StateStuck {
		t.Fatalf("state after a failed pass = %s, want stuck", got)
	}
	o := watchOutcome{metaDir: meta}
	o.note(time.Now(), time.Second, fmt.Errorf("refresh: %w", fs.ErrLocked))
	if got := state(); got != indexhealth.StateStuck {
		t.Errorf("an update that never ran changed the state to %s", got)
	}
	o.note(time.Now(), time.Second, nil)
	if got := state(); got != indexhealth.StateReady {
		t.Errorf("state after the watcher's update = %s, want ready", got)
	}
}

// TestAFailedWatcherUpdateIsReportedAndRetried: its failure was only in the
// watcher's own log, and nothing tried again until the next edit.
func TestAFailedWatcherUpdateIsReportedAndRetried(t *testing.T) {
	meta := t.TempDir()
	o := watchOutcome{metaDir: meta}
	start := time.Now()
	o.note(start, 0, errors.New("context deadline exceeded"))
	if last := autorun.Read(meta); last == nil || last.Error == "" {
		t.Fatalf("the failure is not recorded: %+v", last)
	}
	if o.retryDue(start.Add(watchRetryFirst - time.Second)) {
		t.Error("retried before its wait was over")
	}
	if !o.retryDue(start.Add(watchRetryFirst)) {
		t.Error("not retried when its wait was over")
	}
	if o.retryDue(start.Add(time.Hour)) {
		t.Error("one failure is retried twice")
	}
	for range 20 {
		o.note(start, 0, errors.New("again"))
	}
	if !o.retryDue(start.Add(watchRetryMax)) {
		t.Error("a long run of failures waits longer than the maximum")
	}
}
