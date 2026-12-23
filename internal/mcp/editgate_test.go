package mcp

import "testing"

// TestEditGateFollowsTheVerdict: safe only for a proven answer, blocked when
// the build breaks or coverage cannot support the rows, review otherwise.
func TestEditGateFollowsTheVerdict(t *testing.T) {
	parallelTest(t)
	for status, want := range map[VerdictStatus]EditGate{
		VerdictProven:      EditSafe,
		VerdictStrong:      EditReview,
		VerdictIncomplete:  EditReview,
		VerdictMixed:       EditReview,
		VerdictWeak:        EditReview,
		VerdictEmpty:       EditReview,
		VerdictUnreliable:  EditBlocked,
		VerdictBreaksBuild: EditBlocked,
	} {
		if got := EditGateFor(status); got != want {
			t.Errorf("%s -> %s, want %s", status, got, want)
		}
	}
	r := &Response{Items: []Item{{Confidence: "exact"}, {Confidence: "medium"}}}
	r.gradeSelf()
	if r.Verdict == nil || r.Verdict.Edit != EditReview {
		t.Fatalf("a mixed answer: %+v, want review", r.Verdict)
	}
}
