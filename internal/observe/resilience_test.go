package observe

import (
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
