package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
	"github.com/satyendrakumarsingh/graphlume/internal/ticket"
)

// retaker is a writer that takes reindex.lock, holds it briefly, lets go and
// takes it again at once, as `watch` does under a stream of edits and as
// serve's edit check does with six clients asking: every holder is short, and
// the lock is never free for longer than it takes to call TryLock again.
func retaker(t *testing.T, lockPath string, prio int, wait time.Duration, fair bool) (stop func(), passes *atomic.Int64) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	passes = &atomic.Int64{}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for ctx.Err() == nil {
			l, err := acquireIndexLock(ctx, lockPath, prio, wait, fair)
			if err != nil {
				continue
			}
			passes.Add(1)
			select {
			case <-ctx.Done():
			case <-time.After(15 * time.Millisecond):
			}
			_ = l.Unlock()
		}
	}()
	return func() { cancel(); wg.Wait() }, passes
}

// An explicit command (index, resolve, migrate, enrich's import) waiting for
// reindex.lock gets it while a watcher or an edit check keeps re-taking it in
// short passes, with fair_lock off and on. In the torture run the waiting
// command lost every race to the holder's next pass and failed after its
// 30 s with "another index is running (pid N, graphlume watch, running for
// 3s)"; with fair_lock the edit check's higher priority still beat it.
//
// The wait is generous so a loaded machine (the race detector, a parallel
// suite) does not read as starvation: a starved command never gets the lock
// at all, while one taking turns gets it within a few holders' passes.
func TestAnExplicitCommandIsNotStarvedByShortHolders(t *testing.T) {
	old := indexLockWait
	indexLockWait = 3 * time.Second
	t.Cleanup(func() { indexLockWait = old })

	for _, tc := range []struct {
		name string
		prio int
		wait time.Duration
	}{
		{"watch", prioBackground, watchLockWait},
		{"edit check", prioAgent, lockWait},
		{"embedder", prioIdle, 0},
	} {
		for _, fair := range []bool{false, true} {
			name := tc.name + "/fair_lock=off"
			if fair {
				name = tc.name + "/fair_lock=on"
			}
			t.Run(name, func(t *testing.T) {
				dbPath := filepath.Join(t.TempDir(), "index.db")
				lockPath := filepath.Join(filepath.Dir(dbPath), "reindex.lock")
				stop, passes := retaker(t, lockPath, tc.prio, tc.wait, fair)
				defer stop()
				deadline := time.Now().Add(30 * time.Second)
				for passes.Load() < 3 && time.Now().Before(deadline) {
					time.Sleep(5 * time.Millisecond)
				}
				if passes.Load() < 3 {
					t.Fatal("the simulated writer never got going")
				}
				start := time.Now()
				unlock, err := lockIndexFair(context.Background(), dbPath, fair)
				if err != nil {
					t.Fatalf("the waiting command was starved: %v", err)
				}
				took := time.Since(start)
				unlock()
				if took > indexLockWait {
					t.Errorf("took %s to get the lock from %s-long holders; want it within its %s wait", took, 15*time.Millisecond, indexLockWait)
				}
			})
		}
	}
}

// Several explicit commands waiting at once while a watcher keeps re-taking
// the lock: each gets it in turn, none fails.
func TestWaitingCommandsAllGetTheLockPastAWatcher(t *testing.T) {
	old := indexLockWait
	indexLockWait = 3 * time.Second
	t.Cleanup(func() { indexLockWait = old })
	for _, fair := range []bool{false, true} {
		dbPath := filepath.Join(t.TempDir(), "index.db")
		lockPath := filepath.Join(filepath.Dir(dbPath), "reindex.lock")
		stop, _ := retaker(t, lockPath, prioBackground, watchLockWait, fair)
		errs := make(chan error, 4)
		var holding atomic.Int32
		for i := 0; i < 4; i++ {
			go func() {
				unlock, err := lockIndexFair(context.Background(), dbPath, fair)
				if err == nil {
					// Each holds it in turn: no two commands at once.
					if n := holding.Add(1); n != 1 {
						err = fmt.Errorf("%d commands held the lock at once", n)
					}
					runtime.Gosched()
					holding.Add(-1)
					unlock()
				}
				errs <- err
			}()
		}
		for i := 0; i < 4; i++ {
			if err := <-errs; err != nil {
				t.Errorf("fair_lock=%v: a waiting command failed: %v", fair, err)
			}
		}
		stop()
	}
}

// One holder that never lets go still fails the wait after indexLockWait,
// naming it: the wait is extended only while the lock changes hands.
func TestAStuckHolderStillFailsTheWait(t *testing.T) {
	old := indexLockWait
	indexLockWait = 300 * time.Millisecond
	t.Cleanup(func() { indexLockWait = old })
	for _, fair := range []bool{false, true} {
		dbPath := filepath.Join(t.TempDir(), "index.db")
		lockPath := filepath.Join(filepath.Dir(dbPath), "reindex.lock")
		held, err := acquireIndexLock(context.Background(), lockPath, prioBackground, 0, fair)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err = lockIndexFair(context.Background(), dbPath, fair)
		took := time.Since(start)
		_ = held.Unlock()
		if err == nil || !strings.Contains(err.Error(), "another index is running (pid ") {
			t.Fatalf("fair_lock=%v: err = %v, want the holder named", fair, err)
		}
		if took < indexLockWait || took > indexLockWait+time.Second {
			t.Errorf("fair_lock=%v: gave up after %s, want about %s", fair, took, indexLockWait)
		}
	}
}

// A writer that is not an explicit command never takes the lock while one
// waits, even at the instant the lock is free: with fair_lock off it used to
// win every such race, and with it on the edit check's higher priority put it
// ahead of a waiting command. It waits up to its own bound, then reports the
// lock busy, as it does behind any holder; once nobody waits it takes it.
func TestWritersStepAsideForAWaitingCommand(t *testing.T) {
	parallelTest(t)
	for _, prio := range []int{prioAgent, prioBackground, prioIdle} {
		for _, fair := range []bool{false, true} {
			lockPath := filepath.Join(t.TempDir(), "reindex.lock")
			// A command waiting: its announcement, and with fair_lock its
			// place in the queue, exactly as lockIndexFair holds them.
			announce, err := commandQueue(lockPath).Enter(prioImport)
			if err != nil {
				t.Fatal(err)
			}
			var place *ticket.Ticket
			if fair {
				if place, err = (ticket.Queue{Lock: lockPath, Aging: priorityAging}).Enter(prioImport); err != nil {
					t.Fatal(err)
				}
			}
			for _, wait := range []time.Duration{0, 150 * time.Millisecond} {
				start := time.Now()
				l, err := acquireIndexLock(context.Background(), lockPath, prio, wait, fair)
				if err == nil {
					_ = l.Unlock()
					t.Errorf("prio %d, fair_lock=%v, wait %s: took the free lock ahead of a waiting command", prio, fair, wait)
					continue
				}
				if !errors.Is(err, lockfile.ErrLocked) {
					t.Errorf("prio %d, fair_lock=%v: err = %v, want the lock reported busy", prio, fair, err)
				}
				if took := time.Since(start); took < wait || took > wait+time.Second {
					t.Errorf("prio %d, fair_lock=%v: gave up after %s, want %s", prio, fair, took, wait)
				}
			}
			announce.Leave()
			place.Leave()
			l, err := acquireIndexLock(context.Background(), lockPath, prio, 0, fair)
			if err != nil {
				t.Errorf("prio %d, fair_lock=%v: nobody waits, yet: %v", prio, fair, err)
				continue
			}
			_ = l.Unlock()
		}
	}
}

// lockIndexFair announces its wait while it waits, and only then.
func TestAWaitingCommandIsVisible(t *testing.T) {
	old := indexLockWait
	indexLockWait = 2 * time.Second
	t.Cleanup(func() { indexLockWait = old })
	dbPath := filepath.Join(t.TempDir(), "index.db")
	lockPath := filepath.Join(filepath.Dir(dbPath), "reindex.lock")
	held, err := acquireIndexLock(context.Background(), lockPath, prioBackground, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		unlock, err := lockIndexFair(context.Background(), dbPath, false)
		if err == nil {
			unlock()
		}
		got <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for !commandWaiting(lockPath) {
		if time.Now().After(deadline) {
			t.Fatal("the waiting command is not visible to other writers")
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = held.Unlock()
	if err := <-got; err != nil {
		t.Fatalf("the waiting command: %v", err)
	}
	if commandWaiting(lockPath) {
		t.Error("a command that got the lock is still listed as waiting")
	}
}
