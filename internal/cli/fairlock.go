package cli

import (
	stdctx "context"
	"errors"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
	"github.com/satyendrakumarsingh/graphlume/internal/ticket"
)

// acquireIndexLock takes reindex.lock at prio, waiting up to wait. With fair
// (freshness.fair_lock) the wait is a ticket in priority order with aging;
// without it, today's polling. Either way the holder is named in the sidecar.
func acquireIndexLock(ctx stdctx.Context, lockPath string, prio int, wait time.Duration, fair bool) (*heldLock, error) {
	if !fair {
		return lockWithin(ctx, lockPath, wait)
	}
	q := ticket.Queue{Lock: lockPath, Aging: priorityAging}
	if l, err := lockfile.TryLock(lockPath); err == nil {
		// Free and nobody queued ahead: take it at once, as polling does.
		if !q.ShouldYield() {
			return &heldLock{FileLock: l, pidPath: nameHolder(lockPath)}, nil
		}
		_ = l.Unlock()
	} else if !errors.Is(err, lockfile.ErrLocked) {
		return nil, err
	}
	if wait <= 0 {
		return nil, lockfile.ErrLocked
	}
	wctx, cancel := stdctx.WithTimeout(ctx, wait)
	defer cancel()
	l, err := q.Acquire(wctx, prio)
	if errors.Is(err, stdctx.DeadlineExceeded) && ctx.Err() == nil {
		return nil, lockfile.ErrLocked
	}
	if err != nil {
		return nil, err
	}
	return &heldLock{FileLock: l, pidPath: nameHolder(lockPath)}, nil
}

// indexLockWaiters reports whether a writer waits for lockPath. Always false
// without fair: without tickets nobody is visible.
func indexLockWaiters(lockPath string, fair bool) bool {
	return fair && (ticket.Queue{Lock: lockPath, Aging: priorityAging}).ShouldYield()
}
