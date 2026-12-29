package cli

import (
	"errors"

	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/autorun"
)

// watchOutcome keeps the record `status` and the agents' answers read
// (autorun) true to what the watcher did. Only a hook's pass wrote it, so a
// failed one was still reported as "stuck" after the watcher had brought the
// index up to date, and a watcher's own failure was reported nowhere.
type watchOutcome struct {
	metaDir  string
	failures int
	retryAt  time.Time
}

// watchRetryFirst and watchRetryMax bound the wait before a failed update is
// tried again; it doubles with each failure in a row.
const (
	watchRetryFirst = 30 * time.Second
	watchRetryMax   = 15 * time.Minute
)

func (o *watchOutcome) note(start time.Time, took time.Duration, err error) {
	if errors.Is(err, fs.ErrLocked) {
		return // another pass has the index and records its own outcome
	}
	if err != nil {
		wait := watchRetryMax
		if o.failures < 5 {
			wait = min(watchRetryFirst<<o.failures, watchRetryMax)
		}
		o.failures++
		o.retryAt = start.Add(took).Add(wait)
		_ = autorun.Write(o.metaDir, start, took, err)
		return
	}
	o.failures, o.retryAt = 0, time.Time{}
	if last := autorun.Read(o.metaDir); last != nil && !last.OK {
		_ = autorun.Write(o.metaDir, start, took, nil)
	}
}

// retryDue is true once when a failed update is to be tried again.
func (o *watchOutcome) retryDue(now time.Time) bool {
	if o.retryAt.IsZero() || now.Before(o.retryAt) {
		return false
	}
	o.retryAt = time.Time{}
	return true
}
