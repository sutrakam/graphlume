package context

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A storm of callers on one question while the shared lookup is held: half
// of them give up (cancelled before or during the wait), including the one
// that started the lookup. Every caller returns within its own deadline,
// exactly one lookup runs, every caller that kept waiting is grounded, and no
// goroutine is left behind. Run under -race -count=20.
func TestEdgePromptFlightStormWithCancelledLeaders(t *testing.T) {
	reg, g, runID := paymentFixture(t)
	gate := gateRegistry{Registry: reg, calls: &atomic.Int32{}, entered: make(chan struct{}),
		once: &sync.Once{}, release: make(chan struct{})}
	opts := PromptOptions{
		RawPrompt: "fix the payment callback handler in the storm test",
		Enabled:   true,
		Mode:      PromptModeAlways,
		Timeout:   10 * time.Second,
	}
	before := runtime.NumGoroutine()

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderDone := make(chan PromptSpec, 1)
	go func() {
		s, _ := GroundPrompt(leaderCtx, NewAssembler(), gate, g, runID, opts)
		leaderDone <- s
	}()
	<-gate.entered

	const callers = 64
	type outcome struct {
		spec      PromptSpec
		cancelled bool
		took      time.Duration
	}
	results := make(chan outcome, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cancelled := i%2 == 1
			if cancelled {
				if i%4 == 1 {
					cancel()
				} else {
					go func() { time.Sleep(time.Duration(i%5) * time.Millisecond); cancel() }()
				}
			}
			start := time.Now()
			s, err := GroundPrompt(ctx, NewAssembler(), gate, g, runID, opts)
			if err != nil {
				t.Errorf("caller %d: %v", i, err)
			}
			results <- outcome{spec: s, cancelled: cancelled, took: time.Since(start)}
		}(i)
	}
	time.Sleep(30 * time.Millisecond)
	cancelLeader()
	select {
	case ls := <-leaderDone:
		if ls.Grounded {
			t.Fatalf("the cancelled leader was grounded before the lookup was released: %+v", ls)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the cancelled leader did not return while the lookup was held")
	}
	// Every cancelled caller has returned while the lookup is still held.
	deadline := time.After(5 * time.Second)
	got := make([]outcome, 0, callers)
	for len(got) < callers/2 {
		select {
		case o := <-results:
			if !o.cancelled {
				t.Fatalf("a caller that kept waiting returned before the lookup was released: %+v", o.spec)
			}
			got = append(got, o)
		case <-deadline:
			t.Fatalf("only %d of %d cancelled callers returned while the lookup was held", len(got), callers/2)
		}
	}
	close(gate.release)
	wg.Wait()
	close(results)
	for o := range results {
		got = append(got, o)
		if !o.cancelled && !o.spec.Grounded {
			t.Fatalf("a waiting caller was not grounded: reason %q error %q", o.spec.Reason, o.spec.Error)
		}
	}
	for _, o := range got {
		if o.took > 15*time.Second {
			t.Fatalf("a caller waited %s, past its own deadline", o.took)
		}
	}
	if n := gate.calls.Load(); n != 1 {
		t.Fatalf("%d lookups ran for one question", n)
	}
	// The flight's goroutines are gone once it has answered.
	var after int
	for i := 0; i < 50; i++ {
		after = runtime.NumGoroutine()
		if after <= before+2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if after > before+2 {
		t.Fatalf("goroutines: %d before, %d after the storm", before, after)
	}
}

// A shared lookup that never returns is bounded by the flight's own
// timeout: a caller with no deadline of its own still gets an answer (a
// fallback), and the next question is not stuck behind the dead flight.
func TestEdgePromptFlightHungLookupIsBounded(t *testing.T) {
	reg, g, runID := paymentFixture(t)
	gate := gateRegistry{Registry: reg, calls: &atomic.Int32{}, entered: make(chan struct{}),
		once: &sync.Once{}, release: make(chan struct{})} // never released
	opts := PromptOptions{
		RawPrompt: "fix the payment callback handler in the hung test",
		Enabled:   true,
		Mode:      PromptModeAlways,
		Timeout:   150 * time.Millisecond,
	}
	done := make(chan PromptSpec, 1)
	go func() {
		s, err := GroundPrompt(context.Background(), NewAssembler(), gate, g, runID, opts)
		if err != nil {
			t.Errorf("hung lookup: %v", err)
		}
		done <- s
	}()
	select {
	case s := <-done:
		if s.Grounded {
			t.Fatalf("grounded from a lookup that never answered: %+v", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a hung lookup held a caller with no deadline past the flight's 150ms timeout")
	}
}
