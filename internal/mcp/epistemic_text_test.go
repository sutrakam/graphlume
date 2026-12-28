package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

// A lower-bound answer says so on its first line and in the text, so a client
// that reads only the text is not handed an incomplete caller list as whole.
func TestLowerBoundReachesTheText(t *testing.T) {
	parallelTest(t)
	r := &Response{Summary: "3 callers.", Epistemic: epistemicLowerBound,
		Causes: []string{"2 call(s) of Run are on a receiver the index could not bind, so their callers are not listed"}}
	if lead := r.lead(); !strings.HasPrefix(lead, leadIncomplete) {
		t.Fatalf("a lower-bound answer leads with %q, want %s", lead, leadIncomplete)
	}
	text := r.RenderText()
	if !strings.Contains(text, "epistemic: lower-bound") || !strings.Contains(text, "receiver the index could not bind") {
		t.Fatalf("the text does not carry the lower bound or its cause:\n%s", text)
	}
}

func TestCodeownersReachTheText(t *testing.T) {
	parallelTest(t)
	r := &Response{Summary: "impact.", Codeowners: []string{"@core"}, RequiredReviewers: []string{"@core"}}
	text := r.RenderText()
	if !strings.Contains(text, "codeowners: @core") || !strings.Contains(text, "required_reviewers: @core") {
		t.Fatalf("owners are missing from the text:\n%s", text)
	}
}

// "exact" says every call was attributed; an answer the coverage grades
// unreliable cannot carry it.
func TestExactYieldsToPoorCoverage(t *testing.T) {
	parallelTest(t)
	r := &Response{Epistemic: epistemicExact, Reliability: &Reliability{Level: ReliabilityLow, Lead: "most calls are unbound"}}
	r.reconcileEpistemic()
	if r.Epistemic == epistemicExact {
		t.Fatal("an answer graded UNRELIABLE still claims exact")
	}
	good := &Response{Epistemic: epistemicExact, Reliability: &Reliability{Level: ReliabilityGood}}
	good.reconcileEpistemic()
	if good.Epistemic != epistemicExact {
		t.Fatalf("a well-covered exact answer lost its claim: %q", good.Epistemic)
	}
}

func TestTrustNamesRepositoryStrings(t *testing.T) {
	parallelTest(t)
	raw, err := json.Marshal(Response{Summary: "x", Codeowners: []string{"@core"}, RequiredReviewers: []string{"@core"},
		Flow: &FlowVerdict{}, Boundary: &BoundaryReport{}, LexicalCandidates: []LexicalCandidate{{Path: "a.go"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"codeowners[]", "required_reviewers[]", "flow.gaps[]", "boundary.sites[].call", "lexical_candidates[].path"} {
		if !strings.Contains(string(raw), `"`+f+`"`) {
			t.Errorf("untrusted_fields does not name %s: %s", f, raw)
		}
	}
}
