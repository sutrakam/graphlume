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
		if !cb.Allow() {
			t.Fatalf("expected breaker closed at step %d", i)
		}
		cb.RecordFailure()
	}
	if cb.State() != StateOpen {
		t.Fatalf("expected StateOpen after 5 failures, got %v", cb.State())
	}
	if cb.Allow() {
		t.Fatalf("expected Allow()=false while open")
	}

	now = now.Add(61 * time.Second)
	if !cb.Allow() {
		t.Fatalf("expected Allow()=true after cooldown (half-open)")
	}
	if cb.State() != StateHalfOpen {
		t.Fatalf("expected StateHalfOpen, got %v", cb.State())
	}
	cb.RecordSuccess()
	if cb.State() != StateClosed {
		t.Fatalf("expected StateClosed after half-open success, got %v", cb.State())
	}
}

func TestRingBufferTailDrop(t *testing.T) {
	rb := NewRingBuffer[int](3)
	for i := 0; i < 5; i++ {
		rb.Push(i)
	}
	if rb.Dropped() != 2 {
		t.Fatalf("expected 2 dropped items, got %d", rb.Dropped())
	}
	for want := 0; want < 3; want++ {
		got, ok := rb.TryPop()
		if !ok || got != want {
			t.Fatalf("TryPop = (%d, %v), want (%d, true)", got, ok, want)
		}
	}
	if _, ok := rb.TryPop(); ok {
		t.Fatalf("expected empty ring buffer")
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
	cb.RecordFailure()
	if cb.State() != StateOpen {
		t.Fatalf("state = %v, want open", cb.State())
	}
	advance(11 * time.Second)

	const callers = 64
	var admitted atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if cb.Allow() {
				admitted.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if got := admitted.Load(); got != 1 {
		t.Fatalf("half-open admitted %d callers, want exactly 1", got)
	}
	if cb.Allow() {
		t.Fatal("a second caller was admitted while the probe is in flight")
	}

	// The probe fails: open again, nobody admitted until the next cooldown.
	cb.RecordFailure()
	if cb.State() != StateOpen || cb.Allow() {
		t.Fatalf("after a failed probe: state %v, want open and refusing", cb.State())
	}

	// Next cooldown: one probe again; it succeeds and the breaker closes.
	advance(11 * time.Second)
	if !cb.Allow() || cb.Allow() {
		t.Fatal("want exactly one probe after the second cooldown")
	}
	cb.RecordSuccess()
	if cb.State() != StateClosed || !cb.Allow() || !cb.Allow() {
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
	cb.RecordFailure()
	now = now.Add(11 * time.Second)
	if !cb.Allow() {
		t.Fatal("want the first probe admitted")
	}
	now = now.Add(5 * time.Second)
	if cb.Allow() {
		t.Fatal("a second probe was admitted before the first timed out")
	}
	now = now.Add(6 * time.Second)
	if !cb.Allow() {
		t.Fatal("a probe that never reported wedged the breaker half-open")
	}
}
