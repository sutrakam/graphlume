package ratelimit

import (
	"testing"
	"time"
)

func TestBucketBurstRefillAndRetryAfter(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	l := New()
	l.SetClock(func() time.Time { return now })
	lim := Limit{PerSecond: 2, Burst: 3}
	for i := 0; i < 3; i++ {
		if ok, _ := l.Allow("a", lim); !ok {
			t.Fatalf("request %d refused inside the burst", i)
		}
	}
	ok, wait := l.Allow("a", lim)
	if ok || wait != 500*time.Millisecond {
		t.Fatalf("4th request: ok=%v wait=%v, want refused with 500ms", ok, wait)
	}
	if RetryAfterSeconds(wait) != 1 {
		t.Fatalf("RetryAfterSeconds(%v) = %d", wait, RetryAfterSeconds(wait))
	}
	now = now.Add(500 * time.Millisecond)
	if ok, _ := l.Allow("a", lim); !ok {
		t.Fatal("refused after the bucket refilled one token")
	}
}

func TestZeroLimitAllowsEverything(t *testing.T) {
	t.Parallel()
	l := New()
	for i := 0; i < 100; i++ {
		if ok, _ := l.Allow("a", Limit{}); !ok {
			t.Fatal("zero limit refused")
		}
	}
}

func TestParseRate(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]float64{"10/s": 10, "600/m": 10, "36000/h": 10, " 5 / s ": 5} {
		got, err := ParseRate(in)
		if err != nil || got != want {
			t.Errorf("ParseRate(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "10", "0/s", "-1/s", "x/s", "10/d", "NaN/s", "Inf/s"} {
		if _, err := ParseRate(in); err == nil {
			t.Errorf("ParseRate(%q) accepted", in)
		}
	}
}

func TestEvictionBoundsMemory(t *testing.T) {
	t.Parallel()
	l := New()
	for i := 0; i < maxBuckets+50; i++ {
		l.Allow(string(rune('a'))+time.Duration(i).String(), Limit{PerSecond: 1, Burst: 1})
	}
	if n := len(l.buckets); n > maxBuckets {
		t.Fatalf("%d buckets, want at most %d", n, maxBuckets)
	}
}
