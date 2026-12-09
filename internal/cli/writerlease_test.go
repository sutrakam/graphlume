package cli

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lease"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// TestFollowerHintsAndWaitsForTheStamp: a follower writes the hint and
// returns as soon as a stamp at or after it appears.
func TestFollowerHintsAndWaitsForTheStamp(t *testing.T) {
	parallelTest(t)
	r, root := newTestRefresher(t)
	meta := filepath.Join(root, ".graphlume")
	r.lease = lease.New(meta, time.Hour) // never run: stays a follower
	// The leader's stand-in answers every hint it sees until the test ends.
	// The follower creates the hint and then writes it, so the first stat can
	// see a modification time the write then moves past: answering once from
	// that stat left the follower waiting out its whole wait.
	answered := make(chan struct{})
	helperDone := make(chan struct{})
	defer func() { close(answered); <-helperDone }()
	go func() {
		defer close(helperDone)
		var last time.Time
		for {
			if fi, err := os.Stat(filepath.Join(meta, "reindex.pending")); err == nil && !fi.ModTime().Equal(last) {
				last = fi.ModTime()
				_ = writeRefreshStamp(meta, last.Add(time.Millisecond))
			}
			select {
			case <-answered:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	r.Invalidate()
	start := time.Now()
	out := r.Refresh(context.Background())
	if out.Busy || out.Err != nil || out.Pending != 0 {
		t.Errorf("follower outcome %+v", out)
	}
	if d := time.Since(start); d > asyncEditWait {
		t.Errorf("follower waited %v", d)
	}
	if _, err := os.Stat(filepath.Join(meta, "reindex.lock")); err == nil {
		t.Error("a follower took reindex.lock")
	}
}

// TestFailedLeaderPassKeepsTheHint: a pass that gives up (busy machine,
// another writer, an open error) leaves its hint unhandled, so a later poll
// submits it again; once a pass reports done, the same hint is not passed
// again.
func TestFailedLeaderPassKeepsTheHint(t *testing.T) {
	parallelTest(t)
	r, root := newTestRefresher(t)
	meta := filepath.Join(root, ".graphlume")
	if err := os.WriteFile(filepath.Join(meta, "reindex.pending"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	pass := func(context.Context) bool {
		return calls.Add(1) >= 3 // the first two give up
	}
	var polls atomic.Int64
	leader := func() bool { polls.Add(1); return true }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.pollHints(ctx, meta, 5*time.Millisecond, leader, pass)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for calls.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := calls.Load(); n < 3 {
		cancel()
		<-done
		r.Close()
		t.Fatalf("the hint was passed %d times; a failed pass must leave it for the next poll", n)
	}
	// Twenty polls after the answered pass, counted rather than timed, so a
	// slow machine cannot end the test before the polls have run.
	for after := polls.Load() + 20; polls.Load() < after; {
		if time.Now().After(deadline.Add(25 * time.Second)) {
			t.Fatalf("only %d polls ran", polls.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	r.Close()
	if n := calls.Load(); n != 3 {
		t.Errorf("passes = %d after the hint was answered; want 3", n)
	}
}

// TestCloseLeavesNoQueueBehind: Close reads the queue under asyncMu, and a
// queue asked for after Close is a closed one that runs nothing. Run under
// -race, the concurrent ensureQueue calls catch an unguarded read in Close.
func TestCloseLeavesNoQueueBehind(t *testing.T) {
	parallelTest(t)
	r, _ := newTestRefresher(t)
	r.async = false
	r.queue = nil
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.ensureQueue()
		}()
	}
	r.Close()
	wg.Wait()
	var ran atomic.Bool
	done := r.ensureQueue().Submit("check", prioAgent, func(context.Context) { ran.Store(true) })
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a job submitted after Close is still pending")
	}
	if ran.Load() {
		t.Error("a job submitted after Close ran")
	}
}

// TestStopLeaseWaitsForThePoll: once stop returns, the hint poll has ended,
// so it cannot submit to the queue Close is about to close.
func TestStopLeaseWaitsForThePoll(t *testing.T) {
	parallelTest(t)
	r, _ := newTestRefresher(t)
	stop := r.startLease()
	stopped := make(chan struct{})
	go func() {
		stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("stop did not return")
	}
	if r.lease.IsLeader() {
		t.Error("the lease is still held after stop")
	}
	r.Close()
}

func TestLeaseIsOffOnNetworkFileSystems(t *testing.T) {
	parallelTest(t)
	if useWriterLease(`\\server\share\repo\.graphlume`, true) {
		t.Error("lease used on a UNC path")
	}
	if useWriterLease(t.TempDir(), false) {
		t.Error("lease used with the key off")
	}
	if _, network := store.NetworkFileSystem(t.TempDir()); network {
		t.Skip("temp dir is on a network file system")
	}
	if !useWriterLease(t.TempDir(), true) {
		t.Error("lease not used on a local directory with the key on")
	}
}
