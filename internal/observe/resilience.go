package observe

import (
	"sync"
	"time"
)

// BreakerState represents the state of a CircuitBreaker.
type BreakerState int

const (
	StateClosed BreakerState = iota
	StateOpen
	StateHalfOpen
)

// CircuitBreaker protects interactive callers from slow or failing external
// sinks (such as OTLP collectors) without holding locks across I/O.
type CircuitBreaker struct {
	mu               sync.Mutex
	state            BreakerState
	consecutiveFails int
	windowTotal      int
	windowFails      int
	windowStart      time.Time
	openedAt         time.Time
	// probing is set while the one call half-open admitted is in flight;
	// probeAt is when it was admitted. Every other caller fast-fails until
	// that call records its outcome, or until a Cooldown passes without one
	// (a caller that never records must not wedge the breaker half-open).
	probing bool
	probeAt time.Time

	FailThreshold int
	Cooldown      time.Duration
	Window        time.Duration
	Now           func() time.Time
}

// NewCircuitBreaker returns a CircuitBreaker with production defaults
// (5 consecutive failures or >50% failure rate in 30s, 60s cooldown).
func NewCircuitBreaker() *CircuitBreaker {
	return &CircuitBreaker{
		FailThreshold: 5,
		Cooldown:      60 * time.Second,
		Window:        30 * time.Second,
		Now:           time.Now,
	}
}

func (cb *CircuitBreaker) now() time.Time {
	if cb.Now != nil {
		return cb.Now()
	}
	return time.Now()
}

// Allow reports whether a request may proceed.
//
// Half-open admits exactly one probe: the first caller after the cooldown
// gets true and every other caller gets false until that probe calls
// RecordSuccess or RecordFailure. Admitting every caller would send the whole
// backlog at a sink that has only just stopped failing.
func (cb *CircuitBreaker) Allow() bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	now := cb.now()
	switch cb.state {
	case StateOpen:
		if now.Sub(cb.openedAt) < cb.Cooldown {
			return false
		}
		cb.state = StateHalfOpen
		cb.probing, cb.probeAt = true, now
		return true
	case StateHalfOpen:
		if cb.probing && now.Sub(cb.probeAt) < cb.Cooldown {
			return false
		}
		cb.probing, cb.probeAt = true, now
		return true
	default:
		return true
	}
}

// RecordSuccess records a successful call and closes the breaker if half-open.
func (cb *CircuitBreaker) RecordSuccess() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.consecutiveFails = 0
	cb.probing = false
	cb.recordWindowLocked(false)
	if cb.state == StateHalfOpen {
		cb.state = StateClosed
	}
}

// RecordFailure records a failed call and trips the breaker if thresholds are met.
func (cb *CircuitBreaker) RecordFailure() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.consecutiveFails++
	cb.probing = false
	cb.recordWindowLocked(true)

	thresh := cb.FailThreshold
	if thresh <= 0 {
		thresh = 5
	}
	rateTripped := cb.windowTotal >= thresh && float64(cb.windowFails)/float64(cb.windowTotal) > 0.5
	if cb.state == StateHalfOpen || cb.consecutiveFails >= thresh || rateTripped {
		cb.state = StateOpen
		cb.openedAt = cb.now()
	}
}

func (cb *CircuitBreaker) recordWindowLocked(failed bool) {
	t := cb.now()
	win := cb.Window
	if win <= 0 {
		win = 30 * time.Second
	}
	if cb.windowStart.IsZero() || t.Sub(cb.windowStart) > win {
		cb.windowStart = t
		cb.windowTotal = 0
		cb.windowFails = 0
	}
	cb.windowTotal++
	if failed {
		cb.windowFails++
	}
}

// State returns the current breaker state.
func (cb *CircuitBreaker) State() BreakerState {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	return cb.state
}
