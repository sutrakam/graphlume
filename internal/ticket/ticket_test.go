package ticket

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHeadIsHighestPriorityThenOldest(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "reindex.lock")
	q := Queue{Lock: lock, Aging: time.Hour}
	a, err := q.Enter(2)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Leave()
	time.Sleep(2 * time.Millisecond)
	b, _ := q.Enter(0)
	defer b.Leave()
	time.Sleep(2 * time.Millisecond)
	c, _ := q.Enter(0)
	defer c.Leave()
	head, err := q.Head()
	if err != nil || head != b.Name() {
		t.Errorf("head = %q (%v), want %q", head, err, b.Name())
	}
}

// TestProbesDoNotRecreateLeftTickets: waiters leave while others probe the
// queue. A probe opens only an existing ticket, so none it raced with comes
// back, and a ticket gone between the listing and the probe is not counted.
func TestProbesDoNotRecreateLeftTickets(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "reindex.lock")
	q := Queue{Lock: lock, Aging: time.Hour}
	stop := make(chan struct{})
	var probes sync.WaitGroup
	for i := 0; i < 4; i++ {
		probes.Add(1)
		go func() {
			defer probes.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_, _ = q.Head()
			}
		}()
	}
	for i := 0; i < 200; i++ {
		tk, err := q.Enter(1)
		if err != nil {
			t.Fatal(err)
		}
		tk.Leave()
	}
	close(stop)
	probes.Wait()
	des, err := os.ReadDir(q.dir())
	if err != nil {
		t.Fatal(err)
	}
	for _, de := range des {
		t.Errorf("left behind: %s", de.Name())
	}
	if head, err := q.Head(); err != nil || head != "" {
		t.Errorf("head = %q (%v) with every waiter gone", head, err)
	}
}

func TestADeadTicketIsRemoved(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "reindex.lock")
	q := Queue{Lock: lock, Aging: time.Hour}
	if err := os.MkdirAll(q.dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	dead := filepath.Join(q.dir(), "0-1-999999-0.ticket") // nobody holds its lock
	if err := os.WriteFile(dead, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := q.Acquire(context.Background(), 3)
	if err != nil {
		t.Fatalf("a dead ticket blocked the queue: %v", err)
	}
	_ = l.Unlock()
	if _, err := os.Stat(dead); !os.IsNotExist(err) {
		t.Errorf("dead ticket still there: %v", err)
	}
}

func TestAgingLetsALongWaiterOvertake(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "reindex.lock")
	q := Queue{Lock: lock, Aging: 10 * time.Millisecond}
	old, _ := q.Enter(3)
	defer old.Leave()
	time.Sleep(60 * time.Millisecond) // effective 3-6 = -3
	fresh, _ := q.Enter(0)
	defer fresh.Leave()
	if head, _ := q.Head(); head != old.Name() {
		t.Errorf("head = %q, want the aged waiter %q", head, old.Name())
	}
}

// TestTwoWritersBothFinish: two writers each take the lock 100 times, hold it
// 2ms, and yield when someone waits. Neither starves: both finish, and
// their turns interleave.
func TestTwoWritersBothFinish(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "reindex.lock")
	q := Queue{Lock: lock, Aging: time.Second}
	var wg sync.WaitGroup
	var turns [2]atomic.Int32
	var last atomic.Int32
	var switches atomic.Int32
	// The deadline only stops a writer stuck for good; the test binary's own
	// deadline is the bound, not a wall-clock guess. Two hundred hand-overs
	// polled every 10ms take seconds on an idle machine and far longer on a
	// loaded one or under the race detector, which is not starvation: that
	// is what the hand-over count below measures.
	ctx := context.Background()
	if dl, ok := t.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, dl.Add(-10*time.Second))
		defer cancel()
	}
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				l, err := q.Acquire(ctx, 2)
				if err != nil {
					t.Error(err)
					return
				}
				if prev := last.Swap(int32(w)); prev != int32(w) {
					switches.Add(1)
				}
				turns[w].Add(1)
				time.Sleep(2 * time.Millisecond)
				_ = l.Unlock()
			}
		}(w)
	}
	wg.Wait()
	if turns[0].Load() != 100 || turns[1].Load() != 100 {
		t.Fatalf("turns %d/%d, want 100/100", turns[0].Load(), turns[1].Load())
	}
	if switches.Load() < 50 {
		t.Errorf("only %d hand-overs in 200 turns: one writer kept re-taking the lock", switches.Load())
	}
}

func TestShouldYieldSeesALiveWaiter(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "reindex.lock")
	q := Queue{Lock: lock, Aging: time.Hour}
	if q.ShouldYield() {
		t.Fatal("yield with nobody waiting")
	}
	w, _ := q.Enter(1)
	if !q.ShouldYield() {
		t.Error("no yield with a waiter")
	}
	w.Leave()
	if q.ShouldYield() {
		t.Error("yield after the waiter left")
	}
}
