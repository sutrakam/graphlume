package registry

import (
	"context"
	"testing"
	"time"
)

// TestParseClockCountsConsecutiveStops pins how parse_clock_stops counts: a
// stop on the content and allowance already recorded (or a smaller allowance)
// adds one; a stop on other content, or under a larger allowance, starts at
// one; a parse the clock did not stop removes the row.
func TestParseClockCountsConsecutiveStops(t *testing.T) {
	r, db := newTestRegistry(t)
	ctx := context.Background()
	note := func(hash string, limit time.Duration) {
		t.Helper()
		if err := noteParseClock(ctx, db.Writer(), "big.go", hash, limit); err != nil {
			t.Fatal(err)
		}
	}
	stopsOf := func() (ClockStop, bool) {
		t.Helper()
		all, err := r.ClockStops(ctx)
		if err != nil {
			t.Fatal(err)
		}
		c, ok := all["big.go"]
		return c, ok
	}
	want := func(step string, stops int, limit time.Duration) {
		t.Helper()
		c, ok := stopsOf()
		if !ok || c.Stops != stops || c.Limit != limit {
			t.Fatalf("%s: %+v (present %v), want %d stops under %s", step, c, ok, stops, limit)
		}
	}

	note("h1", 4*time.Second)
	want("first stop", 1, 4*time.Second)
	note("h1", 4*time.Second)
	note("h1", 4*time.Second)
	want("three stops", 3, 4*time.Second)
	if c, _ := stopsOf(); !c.TooSlow("h1", 4*time.Second) || c.TooSlow("h1", 5*time.Second) || c.TooSlow("h2", 4*time.Second) {
		t.Errorf("TooSlow: %+v; want true only for the same content under an allowance not above 4s", c)
	}
	note("h1", 8*time.Second)
	want("a raised allowance", 1, 8*time.Second)
	note("h1", 2*time.Second)
	want("a smaller allowance", 2, 2*time.Second)
	note("h2", 2*time.Second)
	want("other content", 1, 2*time.Second)
	note("h2", 0)
	if c, ok := stopsOf(); ok {
		t.Errorf("a parse the clock did not stop left %+v", c)
	}
}
