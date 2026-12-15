package mcp

import (
	"strings"
	"testing"
)

func TestInPathScopeRejectsTraversalAndBackslash(t *testing.T) {
	globs := []string{"svc/**"}
	if inPathScope(globs, "svc/../../secret.go") {
		t.Fatal("expected traversal path svc/../../secret.go to be rejected")
	}
	if inPathScope(globs, `svc\..\..\secret.go`) {
		t.Fatal("expected backslash traversal path to be rejected")
	}
	if !inPathScope(globs, `svc\handler.go`) {
		t.Fatal("expected normalized backslash path inside scope to be allowed")
	}
}

func TestNarrowRenamePlanClearsTokenAndNoteOnReviewDrop(t *testing.T) {
	r := &Response{
		Notes: []string{
			"To write the 1 proven site(s), call rename again with apply=true and plan_token=tok123",
			"unrelated note",
		},
		RenamePlan: &RenamePlan{
			PlanToken: "tok123",
			Apply:     []RenameEdit{{Path: "svc/a.go", Line: 1}},
			Review:    []RenameEdit{{Path: "secret/b.go", Line: 2}},
		},
	}
	dropped := r.narrowRenamePlan([]string{"svc/**"})
	if dropped != 1 {
		t.Fatalf("expected 1 dropped site, got %d", dropped)
	}
	if r.RenamePlan.PlanToken != "" {
		t.Fatalf("expected PlanToken to be cleared, got %q", r.RenamePlan.PlanToken)
	}
	for _, n := range r.Notes {
		if strings.Contains(n, "plan_token=") {
			t.Fatalf("expected plan_token note to be stripped, still found %q", n)
		}
	}
}

func TestReconcileEpistemicDowngradesIncompleteAndTruncated(t *testing.T) {
	r1 := &Response{
		Epistemic:   epistemicExact,
		Reliability: &Reliability{Level: ReliabilityIncomplete},
	}
	r1.reconcileEpistemic()
	if r1.Epistemic != epistemicLowerBound {
		t.Fatalf("expected ReliabilityIncomplete to downgrade to lower-bound, got %q", r1.Epistemic)
	}

	r2 := &Response{
		Epistemic: epistemicExact,
		Truncated: true,
	}
	r2.reconcileEpistemic()
	if r2.Epistemic != epistemicLowerBound {
		t.Fatalf("expected Truncated to downgrade to lower-bound, got %q", r2.Epistemic)
	}
}

func TestCutToBudgetFitsWithIncompleteOverhead(t *testing.T) {
	items := make([]Item, 40)
	for i := range items {
		items[i] = Item{Kind: "symbol", Name: "fn", Path: "a/b/c.go", Line: i + 1, Excerpt: strings.Repeat("x", 60)}
	}
	r := &Response{Summary: "Found 40 items.", Items: items}
	cut := r.cutToBudget(120)
	if !cut {
		t.Fatal("expected cutToBudget to truncate")
	}
	limit := 120*bytesPerTokenEstimate - etagLineReserve
	if got := len(r.RenderText()); got > limit {
		t.Fatalf("expected rendered text <= %d bytes, got %d", limit, got)
	}
}
