package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

func seedChargeSitesPending(paths ...string) func(context.Context, *registry.Registry, int64) {
	return func(ctx context.Context, reg *registry.Registry, runID int64) {
		seedChargeSites(ctx, reg, runID)
		var pc []registry.PendingChange
		for _, p := range paths {
			pc = append(pc, registry.PendingChange{Path: p, Kind: "modified"})
		}
		if err := reg.SetPendingChanges(ctx, runID, pc); err != nil {
			panic(err)
		}
	}
}

// TestAnswerOnAPendingFileLeadsIncomplete: the answer's rows sit in a file an
// update has not applied yet, so its first line must say so and name it.
func TestAnswerOnAPendingFileLeadsIncomplete(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedChargeSitesPending("billing/billing.go", "other/x.go"))
	text, res := answer(t, sess, "impact", map[string]any{"symbol": "Charge"})
	if res.IsError {
		t.Fatalf("impact failed:\n%s", text)
	}
	first := firstLine(text)
	if !strings.HasPrefix(first, leadIncomplete) && !strings.HasPrefix(first, leadUnreliable) &&
		!strings.HasPrefix(first, leadUnknown) && !strings.HasPrefix(first, leadUnverified) {
		t.Errorf("first line has no lead word: %q", first)
	}
	if !strings.Contains(first, "billing/billing.go is part of an update not yet applied") {
		t.Errorf("first line does not name the pending file: %q", first)
	}
	if !strings.Contains(text, "2 changed file(s) are not applied yet") {
		t.Errorf("answer does not count the pending files:\n%s", text)
	}
}

// TestPendingElsewhereIsANoteNotALead: a pending file the answer does not
// draw on is worth a note, not a lead.
func TestPendingElsewhereIsANoteNotALead(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedChargeSitesPending("other/x.go"))
	text, _ := answer(t, sess, "impact", map[string]any{"symbol": "Charge"})
	if strings.Contains(firstLine(text), "part of an update not yet applied") {
		t.Errorf("a file the answer does not use was put in the lead: %q", firstLine(text))
	}
	if !strings.Contains(text, "1 changed file(s) are not applied yet") {
		t.Errorf("answer does not note the pending update:\n%s", text)
	}
}

// TestNoPendingNoNote guards the common case from noise.
func TestNoPendingNoNote(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedChargeSites)
	if text, _ := answer(t, sess, "impact", map[string]any{"symbol": "Charge"}); strings.Contains(text, "not applied yet") {
		t.Errorf("pending note shown with nothing pending:\n%s", text)
	}
}

// TestPendingLeadAndVerdictAgree: rows the compiler proved, in a file an
// update has not applied yet, lead INCOMPLETE, and the verdict graded beside
// that lead may not tell the agent to act on them.
func TestPendingLeadAndVerdictAgree(t *testing.T) {
	parallelTest(t)
	clause := "billing/billing.go is part of an update not yet applied, so what is shown for it may describe its earlier text"
	r := &Response{
		Items: []Item{
			{Kind: "caller", Name: "Pay", Path: "billing/billing.go", Line: 3, Confidence: "exact", Source: "compiler"},
			{Kind: "caller", Name: "Refund", Path: "billing/billing.go", Line: 9, Confidence: "exact", Source: "compiler"},
		},
		Reliability:   &Reliability{Level: ReliabilityGood},
		pendingClause: clause,
	}
	r.gradeSelf()
	if !strings.HasPrefix(r.lead(), leadIncomplete) {
		t.Fatalf("lead = %q, want %s", r.lead(), leadIncomplete)
	}
	if r.Verdict == nil || r.Verdict.Status != VerdictIncomplete {
		t.Fatalf("verdict = %+v, want %q beside an %s lead", r.Verdict, VerdictIncomplete, leadIncomplete)
	}
	if !strings.Contains(strings.Join(r.Verdict.Signals, "\n"), clause) {
		t.Errorf("verdict signals %q do not say why", r.Verdict.Signals)
	}
	if strings.Contains(r.Verdict.NextStep, "can be used as they are") {
		t.Errorf("next step tells the agent to use rows that may describe earlier text: %q", r.Verdict.NextStep)
	}
}

// TestAnswerCarriesIndexUpdating: while a sliced pass is part way the answer
// header says how far, "index updating: N of M files", and says nothing once
// the pass has ended.
func TestAnswerCarriesIndexUpdating(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, func(ctx context.Context, reg *registry.Registry, runID int64) {
		seedChargeSitesPending("a.go", "b.go", "c.go", "other/x.go")(ctx, reg, runID)
		if err := reg.DropPendingChanges(ctx, runID, []string{"a.go"}); err != nil {
			panic(err)
		}
	})
	text, _ := answer(t, sess, "impact", map[string]any{"symbol": "Charge"})
	if !strings.Contains(text, "index updating: 1 of 4 files") {
		t.Errorf("answer does not carry the pass's progress:\n%s", text)
	}

	done := newGraphTestServer(t, seedChargeSites)
	if text, _ := answer(t, done, "impact", map[string]any{"symbol": "Charge"}); strings.Contains(text, "index updating") {
		t.Errorf("progress shown with no pass part way:\n%s", text)
	}
}
