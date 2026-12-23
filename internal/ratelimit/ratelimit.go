// Package ratelimit is a token bucket per key, for a server shared by a team.
//
// One caller that loops must not use up the capacity the others need, so every
// caller has a bucket of its own: it holds up to burst requests, refills at
// rate requests a second, and a request that finds it empty is refused with the
// time to wait. Buckets never share capacity.
package ratelimit

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxBuckets bounds memory when keys are client addresses, which a caller
// chooses. Past it, buckets that have refilled completely (so forgetting them
// changes nothing) are dropped first.
const maxBuckets = 10000

// Limit is a refill rate and a burst size. The zero Limit means unlimited.
type Limit struct {
	// PerSecond is the sustained rate.
	PerSecond float64
	// Burst is the bucket size: how many requests may arrive at once.
	Burst int
}

// Zero reports whether the limit is unset.
func (l Limit) Zero() bool { return l.PerSecond <= 0 }

// ParseRate reads "10/s", "600/m" or "36000/h" as requests per second.
func ParseRate(s string) (float64, error) {
	num, unit, ok := strings.Cut(strings.TrimSpace(s), "/")
	if !ok {
		return 0, errors.New("rate must look like 10/s, 600/m or 36000/h")
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(num), 64)
	if err != nil || n <= 0 || math.IsInf(n, 0) || math.IsNaN(n) {
		return 0, errors.New("rate must start with a positive number, as in 10/s")
	}
	switch strings.TrimSpace(unit) {
	case "s":
		return n, nil
	case "m":
		return n / 60, nil
	case "h":
		return n / 3600, nil
	}
	return 0, fmt.Errorf("rate unit must be s, m or h, as in %s/s", strings.TrimSpace(num))
}

type bucket struct {
	tokens float64
	last   time.Time
	limit  Limit
}

// Limiter holds one bucket per key. It is safe for concurrent use.
type Limiter struct {
	mu      sync.Mutex
	now     func() time.Time
	buckets map[string]*bucket
}

// New returns an empty Limiter.
func New() *Limiter {
	return &Limiter{now: time.Now, buckets: map[string]*bucket{}}
}

// SetClock replaces the time source; for tests.
func (l *Limiter) SetClock(now func() time.Time) {
	l.mu.Lock()
	l.now = now
	l.mu.Unlock()
}

// Allow takes one request from key's bucket. When the bucket is empty it
// returns false and how long until a request would be let through. A zero
// limit allows everything. A changed limit applies to the next request and
// keeps the tokens the bucket holds, capped at the new burst.
func (l *Limiter) Allow(key string, lim Limit) (bool, time.Duration) {
	if lim.Zero() {
		return true, 0
	}
	if lim.Burst < 1 {
		lim.Burst = 1
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= maxBuckets {
			l.evict(now)
		}
		b = &bucket{tokens: float64(lim.Burst), last: now}
		l.buckets[key] = b
	}
	b.limit = lim
	if el := now.Sub(b.last); el > 0 {
		b.tokens = math.Min(float64(lim.Burst), b.tokens+el.Seconds()*lim.PerSecond)
		b.last = now
	}
	if b.tokens > float64(lim.Burst) {
		b.tokens = float64(lim.Burst)
	}
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	wait := time.Duration((1 - b.tokens) / lim.PerSecond * float64(time.Second))
	return false, wait
}

// evict drops buckets that have refilled completely. Callers hold l.mu.
func (l *Limiter) evict(now time.Time) {
	for k, b := range l.buckets {
		full := b.tokens + now.Sub(b.last).Seconds()*b.limit.PerSecond
		if full >= float64(b.limit.Burst) {
			delete(l.buckets, k)
		}
	}
	// Still full of active keys: refuse to grow without bound by dropping
	// arbitrary ones; a dropped bucket only gives its owner a fresh burst.
	for k := range l.buckets {
		if len(l.buckets) < maxBuckets {
			break
		}
		delete(l.buckets, k)
	}
}

// RetryAfterSeconds is wait rounded up to whole seconds, at least 1, for the
// Retry-After header.
func RetryAfterSeconds(wait time.Duration) int {
	s := int(math.Ceil(wait.Seconds()))
	if s < 1 {
		return 1
	}
	return s
}
