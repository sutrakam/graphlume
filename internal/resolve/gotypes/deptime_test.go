package gotypes

import "testing"

// The time spent loading dependencies and the standard library from source is
// what an export-data cache could save; it is measured, not assumed.
func TestDepTimeIsMeasured(t *testing.T) {
	res := checkFixture(t)
	if res.Stats.Dependencies == 0 {
		t.Skip("fixture loaded no dependency")
	}
	if res.Stats.DepTime <= 0 || res.Stats.DepTime > res.Stats.Elapsed {
		t.Fatalf("DepTime = %v, Elapsed = %v", res.Stats.DepTime, res.Stats.Elapsed)
	}
}
