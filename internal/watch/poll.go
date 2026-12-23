package watch

import "time"

// newPollBackend is the backend used when the probe finds the file system
// reports no events: the directory scanner with no kernel hints, so a size and
// modification-time sweep of every watched directory is the only way anything
// is noticed. It is rate-limited by sweepGap: never more often than poll and
// never more often than sweepDutyFactor times the last sweep's duration.
func newPollBackend(poll time.Duration) backend {
	return newScanBackend(nil, poll)
}

// sweepGap is the wait before the next sweep, given the configured minimum and
// how long the last sweep took. It keeps sweeping to about a twentieth of one
// core and never lets the gap exceed maxPollInterval.
func sweepGap(poll, took time.Duration) time.Duration {
	return max(poll, min(sweepDutyFactor*took, maxPollInterval))
}
