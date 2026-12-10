package watch

import (
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/power"
)

// DefaultMaxDefer is the longest a background refresh waits for the machine
// to leave low battery or thermal pressure (watch.max_defer).
const DefaultMaxDefer = 10 * time.Minute

// Deferral decides whether a background index refresh waits. While the
// machine is short of power or hot a refresh waits, but never longer than
// Max from the first time it was held: a stale index is the worse outcome
// once the wait has run out. Not safe for concurrent use; the watch loop owns
// one.
type Deferral struct {
	// Source reads the machine's power state; nil never defers.
	Source power.Source
	// Clock is the time source; nil uses the real clock.
	Clock Clock
	// Max is the longest wait; zero or negative never defers.
	Max time.Duration

	since time.Time
}

// Hold reports whether the refresh should wait now, and when it does, why
// and the point at which the wait ends. The first held call starts the wait.
func (d *Deferral) Hold() (hold bool, why string, until time.Time) {
	if d == nil || d.Source == nil || d.Max <= 0 {
		return false, "", time.Time{}
	}
	clock := d.Clock
	if clock == nil {
		clock = RealClock{}
	}
	constrained, why := d.Source.Status().Constrained()
	if !constrained {
		d.since = time.Time{}
		return false, "", time.Time{}
	}
	now := clock.Now()
	if d.since.IsZero() {
		d.since = now
	}
	until = d.since.Add(d.Max)
	if !now.Before(until) {
		return false, "", time.Time{}
	}
	return true, why, until
}

// Done ends a wait: call it once the refresh has run, so the next one gets a
// full Max again.
func (d *Deferral) Done() {
	if d != nil {
		d.since = time.Time{}
	}
}
