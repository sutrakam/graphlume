package pipeline

import "testing"

// TestImportYieldRestartsWhenSomeoneWrote: decideAfterYield keeps going when
// nothing moved, restarts when the run moved, and stops restarting after the
// limit.
func TestImportYieldRestartsWhenSomeoneWrote(t *testing.T) {
	cases := []struct {
		name              string
		sameRun           bool
		seqBefore, seqNow int64
		restarts          int
		want              importResume
	}{
		{"nothing wrote", true, 5, 5, 0, resumeContinue},
		{"someone wrote", true, 5, 6, 0, resumeRestart},
		{"run replaced", false, 5, 5, 0, resumeRestart},
		{"restart limit reached", true, 5, 9, maxImportRestarts, resumeContinueHolding},
	}
	for _, tc := range cases {
		if got := decideAfterYield(tc.sameRun, tc.seqBefore, tc.seqNow, tc.restarts); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
