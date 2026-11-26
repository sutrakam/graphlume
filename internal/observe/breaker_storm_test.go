package observe

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A half-open storm, repeated: in every cycle the breaker trips, the
// cooldown passes, and 128 callers race Allow while others read State and
// read State. Exactly one caller is
// admitted per cycle, and the breaker ends each cycle in the state its probe
// decided. Run under -race -count=20.
func TestEdgeHalfOpenStormAdmitsOneProbePerCycle(t *testing.T) {
	var mu sync.Mutex
	now := time.Unix(1700000000, 0)
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }

	cb := NewCircuitBreaker()
	cb.FailThreshold = 1
	cb.Cooldown = 10 * time.Second
	cb.Now = clock

	for cycle := 0; cycle < 200; cycle++ {
		trip, ok := cb.Allow()
		if !ok {
			t.Fatalf("cycle %d: a closed breaker refused", cycle)
		}
		trip.Failure()
		if cb.State() != StateOpen {
			t.Fatalf("cycle %d: state %v after a failure, want open", cycle, cb.State())
		}
		advance(11 * time.Second)

		const callers = 128
		var admitted atomic.Int32
		var probe atomic.Pointer[Admission]
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < callers; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				if i%16 == 0 {
					_ = cb.State()
				}
				if a, ok := cb.Allow(); ok {
					admitted.Add(1)
					probe.Store(&a)
				}
			}(i)
		}
		close(start)
		wg.Wait()
		if got := admitted.Load(); got != 1 {
			t.Fatalf("cycle %d: half-open admitted %d callers, want 1", cycle, got)
		}
		if cycle%2 == 0 {
			probe.Load().Success()
			if cb.State() != StateClosed {
				t.Fatalf("cycle %d: a successful probe left the breaker %v", cycle, cb.State())
			}
		} else {
			probe.Load().Failure()
			if _, ok := cb.Allow(); cb.State() != StateOpen || ok {
				t.Fatalf("cycle %d: a failed probe left the breaker %v and admitting", cycle, cb.State())
			}
			advance(11 * time.Second)
			again, ok := cb.Allow()
			if !ok {
				t.Fatalf("cycle %d: no probe after the second cooldown", cycle)
			}
			again.Success()
		}
	}
}

// The same storm on the real clock with a short cooldown, with callers
// recording outcomes concurrently: nothing deadlocks and the race detector
// stays quiet. Bounded by its own deadline.
func TestEdgeBreakerRealClockStormTerminates(t *testing.T) {
	cb := NewCircuitBreaker()
	cb.FailThreshold = 3
	cb.Cooldown = time.Millisecond
	cb.Window = 5 * time.Millisecond
	deadline := time.Now().Add(500 * time.Millisecond)
	var wg sync.WaitGroup
	for g := 0; g < 32; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for n := 0; time.Now().Before(deadline); n++ {
				if a, ok := cb.Allow(); ok {
					if (g+n)%3 == 0 {
						a.Success()
					} else {
						a.Failure()
					}
				}
			}
		}(g)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("breaker storm did not terminate")
	}
}

// A call admitted while the breaker was still closed, and finishing only
// after it tripped and went half-open, must not decide the half-open state:
// only the probe may. Otherwise a slow call from before the outage closes the
// breaker while the probe is still unanswered, and the whole backlog is sent
// at a sink that has not been shown to recover.
func TestEdgeStaleSuccessDoesNotCloseHalfOpen(t *testing.T) {
	now := time.Unix(1700000000, 0)
	cb := NewCircuitBreaker()
	cb.FailThreshold = 1
	cb.Cooldown = 10 * time.Second
	cb.Now = func() time.Time { return now }

	slow, ok := cb.Allow() // the slow call, admitted while closed
	if !ok {
		t.Fatal("closed breaker refused")
	}
	other, _ := cb.Allow()
	other.Failure() // another call fails: open
	now = now.Add(11 * time.Second)
	if _, ok := cb.Allow(); !ok { // the probe
		t.Fatal("no probe after the cooldown")
	}
	slow.Success() // ...but this is the slow call from before, not the probe
	if cb.State() == StateClosed {
		t.Fatalf("a call admitted before the breaker opened closed it while the probe was unanswered " +
			"(see finding: breaker cannot tell the probe's outcome from a stale caller's)")
	}
}
