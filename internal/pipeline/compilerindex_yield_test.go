package pipeline

import "testing"

// TestImportYieldRestartsWhenSomeoneWrote: decideAfterYield keeps going when
// nothing moved and restarts when the run moved. Past the limit a moved run
// still restarts (once more, holding the lock): carrying on would import into
// a run that was replaced or written while unlocked.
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
		{"restart limit reached, run written", true, 5, 9, maxImportRestarts, resumeRestartHolding},
		{"restart limit reached, run replaced", false, 5, 5, maxImportRestarts, resumeRestartHolding},
		{"restart limit reached, nothing wrote", true, 5, 5, maxImportRestarts, resumeContinue},
	}
	for _, tc := range cases {
		if got := decideAfterYield(tc.sameRun, tc.seqBefore, tc.seqNow, tc.restarts); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
