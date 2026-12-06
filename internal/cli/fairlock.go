package cli

import (
	stdctx "context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
	"github.com/satyendrakumarsingh/graphlume/internal/ticket"
)

// Two kinds of writer share reindex.lock.
//
// An explicit command (index, resolve, migrate, enrich's import, doctor
// --vacuum, snapshot, ...) takes it once, through lockIndexFair, and a person
// or a script is waiting for it. Every other writer (watch, serve's edit check
// and lease drain, a git hook's background pass, embeddings) takes it in short
// passes, again and again, through acquireIndexLock.
//
// The second kind used to starve the first: a watcher under a stream of edits
// let go of the lock and took it again in the same instant, so a command that
// polled for it lost every race and failed after its wait, naming a holder
// that had been running for 3 seconds. With freshness.fair_lock the edit
// check's higher priority still put it ahead. So a waiting command announces
// itself (a ticket in commandQueue, held for the length of its wait), and a
// writer of the second kind does not take the lock while one is announced,
// with fair_lock on or off. It waits within its own bound as it would behind
// any holder, then reports the lock busy; its next pass picks the work up.

// commandQueue holds one ticket per explicit command waiting for lockPath.
// Its tickets are ordered by arrival, so waiting commands also take the lock
// in turn among themselves with fair_lock off.
func commandQueue(lockPath string) ticket.Queue {
	return ticket.Queue{Lock: lockPath + ".commands"}
}

// commandWaiting reports whether an explicit command waits for lockPath.
func commandWaiting(lockPath string) bool { return commandQueue(lockPath).ShouldYield() }

// lockPoll is how often a writer that steps aside looks again while it
// waits, as lockfile.Within polls; commandPoll is a waiting command's, as
// the ticket queue polls.
const (
	lockPoll    = 25 * time.Millisecond
	commandPoll = 10 * time.Millisecond
)

// acquireIndexLock takes reindex.lock at prio for a writer that is not an
// explicit command, waiting up to wait. It steps aside while a command waits.
// With fair (freshness.fair_lock) the wait is a ticket in priority order with
// aging; without it, polling. Either way the holder is named in the sidecar.
func acquireIndexLock(ctx stdctx.Context, lockPath string, prio int, wait time.Duration, fair bool) (*heldLock, error) {
	deadline := time.Now().Add(wait)
	if !fair {
		return lockStepAside(ctx, lockPath, deadline)
	}
	for commandWaiting(lockPath) {
		if !time.Now().Before(deadline) {
			return nil, lockfile.ErrLocked
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(lockPoll):
		}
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
	rest := time.Until(deadline)
	if rest <= 0 {
		return nil, lockfile.ErrLocked
	}
	wctx, cancel := stdctx.WithTimeout(ctx, rest)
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

// lockStepAside polls for lockPath until deadline, trying it only while no
// command waits.
func lockStepAside(ctx stdctx.Context, lockPath string, deadline time.Time) (*heldLock, error) {
	for {
		if !commandWaiting(lockPath) {
			l, err := lockfile.TryLock(lockPath)
			if err == nil {
				return &heldLock{FileLock: l, pidPath: nameHolder(lockPath)}, nil
			}
			if !errors.Is(err, lockfile.ErrLocked) {
				return nil, err
			}
		}
		if !time.Now().Before(deadline) {
			return nil, lockfile.ErrLocked
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(lockPoll):
		}
	}
}

// tryCommandLock is an explicit command's first, immediate try: the lock is
// free and no other command (with fair, no writer at all) waits for it.
func tryCommandLock(lockPath string, fair bool) (*heldLock, error) {
	if commandWaiting(lockPath) {
		return nil, lockfile.ErrLocked
	}
	l, err := lockfile.TryLock(lockPath)
	if err != nil {
		return nil, err
	}
	if fair && (ticket.Queue{Lock: lockPath, Aging: priorityAging}).ShouldYield() {
		_ = l.Unlock()
		return nil, lockfile.ErrLocked
	}
	return &heldLock{FileLock: l, pidPath: nameHolder(lockPath)}, nil
}

// commandWaitCap bounds an explicit command's whole wait, as a multiple of
// indexLockWait, for holders that keep changing and still never let it in (a
// build older than this one, which does not step aside).
const commandWaitCap = 10

// waitCommandLock is an explicit command's wait for lockPath. It announces
// itself in commandQueue for as long as it waits, takes the lock in turn
// after the commands that arrived first (with fair, in the ticket queue at
// prioImport), and gives up when one holder has kept the lock for wait with
// no change of hands, or after commandWaitCap times wait in all. While the
// lock keeps changing hands the wait goes on: those holders are short and
// step aside for it.
func waitCommandLock(ctx stdctx.Context, lockPath string, wait time.Duration, fair bool) (*heldLock, error) {
	// A directory that refuses the ticket leaves the wait unannounced.
	announce, _ := commandQueue(lockPath).Enter(prioImport)
	defer announce.Leave()

	wctx, cancel := stdctx.WithCancel(ctx)
	defer cancel()
	var stalled atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if watchHolder(wctx, lockPath, wait) {
			stalled.Store(true)
			cancel()
		}
	}()
	defer wg.Wait()
	defer cancel()

	var l *lockfile.Lock
	var err error
	if fair {
		l, err = (ticket.Queue{Lock: lockPath, Aging: priorityAging}).Acquire(wctx, prioImport)
	} else {
		l, err = commandTurn(wctx, lockPath, announce)
	}
	if err != nil {
		if stalled.Load() && ctx.Err() == nil {
			return nil, lockfile.ErrLocked
		}
		return nil, err
	}
	return &heldLock{FileLock: l, pidPath: nameHolder(lockPath)}, nil
}

// commandTurn waits until own is the first waiting command, then polls
// for the lock. With no ticket of its own it polls at once.
func commandTurn(ctx stdctx.Context, lockPath string, own *ticket.Ticket) (*lockfile.Lock, error) {
	q := commandQueue(lockPath)
	for {
		head := ""
		if own != nil {
			head, _ = q.Head()
		}
		if own == nil || head == "" || head == own.Name() {
			l, err := lockfile.TryLock(lockPath)
			if err == nil || !errors.Is(err, lockfile.ErrLocked) {
				return l, err
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(commandPoll):
		}
	}
}

// watchHolder returns true when the lock's holder has not changed for wait,
// or the whole wait has reached commandWaitCap times wait; false when ctx
// ends first. A change is any change of the sidecar, which every holder
// rewrites when it takes the lock and removes when it lets go.
func watchHolder(ctx stdctx.Context, lockPath string, wait time.Duration) bool {
	began := time.Now()
	last, token := began, holderToken(lockPath)
	every := min(25*time.Millisecond, max(wait/8, time.Millisecond))
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
		}
		now := time.Now()
		if tok := holderToken(lockPath); tok != token {
			token, last = tok, now
		}
		if now.Sub(last) >= wait || now.Sub(began) >= commandWaitCap*wait {
			return true
		}
	}
}

// holderToken is the content of the lock's sidecar, "" when there is none.
func holderToken(lockPath string) string {
	b, err := os.ReadFile(filepath.Clean(lockPath + ".pid"))
	if err != nil {
		return ""
	}
	return string(b)
}

// indexLockWaiters reports whether a writer waits for lockPath: a command
// (index, resolve, migrate...) announced in the command queue, with fair on
// or off, or with fair on any writer holding a ticket.
func indexLockWaiters(lockPath string, fair bool) bool {
	return commandWaiting(lockPath) || (fair && (ticket.Queue{Lock: lockPath, Aging: priorityAging}).ShouldYield())
}
