package observe

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOTLPCircuitBreakerTripsAndRecovers(t *testing.T) {
	now := time.Unix(1700000000, 0)
	cb := NewCircuitBreaker()
	cb.FailThreshold = 5
	cb.Cooldown = 60 * time.Second
	cb.Now = func() time.Time { return now }

	for i := 0; i < 5; i++ {
		a, ok := cb.Allow()
		if !ok {
			t.Fatalf("expected breaker closed at step %d", i)
		}
		a.Failure()
	}
	if cb.State() != StateOpen {
		t.Fatalf("expected StateOpen after 5 failures, got %v", cb.State())
	}
	if _, ok := cb.Allow(); ok {
		t.Fatalf("expected Allow()=false while open")
	}

	now = now.Add(61 * time.Second)
	probe, ok := cb.Allow()
	if !ok {
		t.Fatalf("expected Allow()=true after cooldown (half-open)")
	}
	if cb.State() != StateHalfOpen {
		t.Fatalf("expected StateHalfOpen, got %v", cb.State())
	}
	probe.Success()
	if cb.State() != StateClosed {
		t.Fatalf("expected StateClosed after half-open success, got %v", cb.State())
	}
}

// TestHalfOpenAdmitsOneProbe: after the cooldown, many concurrent callers
// race Allow; exactly one is admitted, and the rest fast-fail until that
// probe records its outcome.
func TestHalfOpenAdmitsOneProbe(t *testing.T) {
	var mu sync.Mutex
	now := time.Unix(1700000000, 0)
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }

	cb := NewCircuitBreaker()
	cb.FailThreshold = 1
	cb.Cooldown = 10 * time.Second
	cb.Now = clock
	trip, _ := cb.Allow()
	trip.Failure()
	if cb.State() != StateOpen {
		t.Fatalf("state = %v, want open", cb.State())
	}
	advance(11 * time.Second)

	const callers = 64
	var admitted atomic.Int32
	var probe atomic.Pointer[Admission]
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if a, ok := cb.Allow(); ok {
				admitted.Add(1)
				probe.Store(&a)
			}
		}()
	}
	close(start)
	wg.Wait()
	if got := admitted.Load(); got != 1 {
		t.Fatalf("half-open admitted %d callers, want exactly 1", got)
	}
	if _, ok := cb.Allow(); ok {
		t.Fatal("a second caller was admitted while the probe is in flight")
	}

	// The probe fails: open again, nobody admitted until the next cooldown.
	probe.Load().Failure()
	if _, ok := cb.Allow(); cb.State() != StateOpen || ok {
		t.Fatalf("after a failed probe: state %v, want open and refusing", cb.State())
	}

	// Next cooldown: one probe again; it succeeds and the breaker closes.
	advance(11 * time.Second)
	second, ok1 := cb.Allow()
	if _, ok2 := cb.Allow(); !ok1 || ok2 {
		t.Fatal("want exactly one probe after the second cooldown")
	}
	second.Success()
	_, ok1 = cb.Allow()
	_, ok2 := cb.Allow()
	if cb.State() != StateClosed || !ok1 || !ok2 {
		t.Fatalf("after a successful probe: state %v, want closed and admitting", cb.State())
	}
}

// A probe whose caller never records must not wedge the breaker: after a
// further cooldown, another probe is admitted.
func TestHalfOpenProbeThatNeverReportsIsReplaced(t *testing.T) {
	now := time.Unix(1700000000, 0)
	cb := NewCircuitBreaker()
	cb.FailThreshold = 1
	cb.Cooldown = 10 * time.Second
	cb.Now = func() time.Time { return now }
	trip, _ := cb.Allow()
	trip.Failure()
	now = now.Add(11 * time.Second)
	first, ok := cb.Allow()
	if !ok {
		t.Fatal("want the first probe admitted")
	}
	now = now.Add(5 * time.Second)
	if _, ok := cb.Allow(); ok {
		t.Fatal("a second probe was admitted before the first timed out")
	}
	now = now.Add(6 * time.Second)
	replacement, ok := cb.Allow()
	if !ok {
		t.Fatal("a probe that never reported wedged the breaker half-open")
	}
	// The replaced probe answering late decides nothing; the replacement does.
	first.Success()
	if cb.State() != StateHalfOpen {
		t.Fatalf("a replaced probe's late answer moved the breaker to %v", cb.State())
	}
	replacement.Success()
	if cb.State() != StateClosed {
		t.Fatalf("the replacement probe's success left the breaker %v", cb.State())
	}
}
