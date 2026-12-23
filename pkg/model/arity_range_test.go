package model

import "testing"

func TestRangeArityRoundTripsAndStaysUnknownToExactReaders(t *testing.T) {
	for _, c := range []struct{ min, max int }{{0, 1}, {1, ArityUnbounded}, {2, 5}, {0, ArityUnbounded}} {
		a := RangeArity(c.min, c.max)
		if a.Known() {
			t.Errorf("RangeArity(%d,%d) reads as an exact count", c.min, c.max)
		}
		min, max, ok := a.Range()
		if !ok || min != c.min || max != c.max {
			t.Errorf("RangeArity(%d,%d).Range() = %d,%d,%v", c.min, c.max, min, max, ok)
		}
		if !a.Allows(c.min) || a.Allows(c.min-1) {
			t.Errorf("RangeArity(%d,%d) allows wrongly at its lower end", c.min, c.max)
		}
	}
	if a := RangeArity(3, 3); !a.Known() || a.Count() != 3 {
		t.Errorf("a one-value range is not the count: %v", a)
	}
	if RangeArity(2, 5).Allows(6) || !RangeArity(1, ArityUnbounded).Allows(40) {
		t.Error("upper end wrong")
	}
	if !ArityUnknown.Allows(9) {
		t.Error("unknown must allow everything")
	}
}
