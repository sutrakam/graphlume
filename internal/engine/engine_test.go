package engine

import "testing"

func TestEdgeCorrectnessIsOffUntilSet(t *testing.T) {
	if EdgeCorrectness() {
		t.Fatal("edge correctness is on by default; it must be off for one release")
	}
	restore := SwapEdgeCorrectness(true)
	if !EdgeCorrectness() {
		t.Fatal("SwapEdgeCorrectness(true) did not turn it on")
	}
	restore()
	if EdgeCorrectness() {
		t.Fatal("restore did not put the previous value back")
	}
}
