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
	// gen changes on every state transition and probe admission; an
	// Admission from an older generation is stale and decides nothing.
	gen uint64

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

// Admission is the breaker's permission for one call. Its outcome must be
// reported through Success or Failure on the Admission itself, so the breaker
// can tell the half-open probe's answer from a call admitted before the
// breaker opened: a slow call from before an outage says nothing about
// whether the sink has recovered.
type Admission struct {
	cb    *CircuitBreaker
	gen   uint64
	probe bool
}

// Allow reports whether a request may proceed and, when it may, returns the
// Admission its outcome is reported on.
//
// Half-open admits exactly one probe: the first caller after the cooldown
// gets true and every other caller gets false until that probe reports.
// Admitting every caller would send the whole backlog at a sink that has only
// just stopped failing.
func (cb *CircuitBreaker) Allow() (Admission, bool) {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	now := cb.now()
	switch cb.state {
	case StateOpen:
		if now.Sub(cb.openedAt) < cb.Cooldown {
			return Admission{}, false
		}
		cb.state = StateHalfOpen
		return cb.admitProbeLocked(now), true
	case StateHalfOpen:
		if cb.probing && now.Sub(cb.probeAt) < cb.Cooldown {
			return Admission{}, false
		}
		return cb.admitProbeLocked(now), true
	default:
		return Admission{cb: cb, gen: cb.gen}, true
	}
}

// admitProbeLocked admits a new probe. A replaced probe (one that never
// reported within a cooldown) is retired by moving to a new generation, so a
// late answer from it decides nothing.
func (cb *CircuitBreaker) admitProbeLocked(now time.Time) Admission {
	cb.gen++
	cb.probing, cb.probeAt = true, now
	return Admission{cb: cb, gen: cb.gen, probe: true}
}

// Success reports that the admitted call succeeded. Only the current probe
// closes a half-open breaker; a stale call's success is ignored.
func (a Admission) Success() {
	if a.cb != nil {
		a.cb.record(a, false)
	}
}

// Failure reports that the admitted call failed. A failed probe reopens the
// breaker; a closed-state failure counts toward the trip thresholds; a stale
// call's failure is ignored, since the breaker already acted on the outage.
func (a Admission) Failure() {
	if a.cb != nil {
		a.cb.record(a, true)
	}
}

func (cb *CircuitBreaker) record(a Admission, failed bool) {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if a.gen != cb.gen {
		return // admitted before the breaker last changed state
	}
	switch cb.state {
	case StateHalfOpen:
		if !a.probe {
			return
		}
		cb.probing = false
		if failed {
			cb.openLocked()
			return
		}
		cb.state = StateClosed
		cb.consecutiveFails = 0
		cb.windowStart = time.Time{}
		cb.gen++
	case StateClosed:
		cb.recordWindowLocked(failed)
		if !failed {
			cb.consecutiveFails = 0
			return
		}
		cb.consecutiveFails++
		thresh := cb.FailThreshold
		if thresh <= 0 {
			thresh = 5
		}
		rateTripped := cb.windowTotal >= thresh && float64(cb.windowFails)/float64(cb.windowTotal) > 0.5
		if cb.consecutiveFails >= thresh || rateTripped {
			cb.openLocked()
		}
	}
}

// openLocked opens the breaker and starts a new generation, which makes every
// call admitted before now stale.
func (cb *CircuitBreaker) openLocked() {
	cb.state = StateOpen
	cb.openedAt = cb.now()
	cb.probing = false
	cb.gen++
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
