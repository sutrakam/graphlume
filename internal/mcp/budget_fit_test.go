package mcp

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/capability/impact"
)

// fitBudget gives up explanations before rows, and never a trust note or the
// marker that opens the answer.
func TestFitBudgetKeepsTrustNotesAndTheMarker(t *testing.T) {
	parallelTest(t)
	trust := []string{
		"NOT VISIBLE (dynamic_dispatch): " + strings.Repeat("a call the index cannot see. ", 30),
		"1 matching secret-bearing file left out.",
	}
	build := func() *Response {
		r := &Response{Summary: "12 item(s).", IndexRevision: 1, IndexStatus: "ready", clipWhy: true,
			Reliability: &Reliability{Level: ReliabilityLow, Lead: "most references are unbound."}}
		r.Notes = slices.Clone(trust)
		r.addDetail("Excluded a: "+strings.Repeat("low score ", 40), "Excluded b: "+strings.Repeat("low score ", 20))
		var items []Item
		for i := range 12 {
			items = append(items, Item{Kind: "function", Name: fmt.Sprintf("fn%02d", i), Path: "a/b.go", Line: i + 1,
				Confidence: "high", Why: strings.Repeat("because ", 25)})
		}
		paginate(r, &Page{Limit: 50, noun: "item(s)", max: 200}, items)
		return r
	}
	full := len(build().RenderText())
	for tokens := full / 4; tokens >= 250; tokens -= 25 {
		r := build()
		base := r.Summary
		r.fitBudget(answerLimit{tokens: tokens, arg: "max_tokens", floor: true}, func(r *Response) {
			r.gradeSelf()
			r.Summary = r.lead() + base
		})
		text := r.RenderText()
		checkBudget(t, fmt.Sprint(tokens), text, tokens)
		if !strings.HasPrefix(firstLine(text), leadUnreliable) {
			t.Errorf("%d tokens: the marker is gone: %s", tokens, firstLine(text))
		}
		for _, n := range trust {
			if !strings.Contains(text, n[:30]) {
				t.Errorf("%d tokens: the trust note %q is gone:\n%s", tokens, n[:30], text)
			}
		}
		if len(r.Items) == 0 {
			t.Errorf("%d tokens: no row is left", tokens)
		}
		if strings.Contains(text, "Excluded a") && len(r.Items) < 12 {
			t.Errorf("%d tokens: rows were cut while an explanation was kept", tokens)
		}
		if !strings.Contains(text, "Excluded a") && !strings.Contains(text, "Left out to fit max_tokens=") {
			t.Errorf("%d tokens: notes were left out without a word:\n%s", tokens, text)
		}
	}
	// One that fits is not touched.
	r := build()
	r.fitBudget(answerLimit{tokens: full, arg: "max_tokens"}, nil)
	if got := len(r.RenderText()); got != full {
		t.Errorf("an answer inside its budget changed from %d to %d bytes", full, got)
	}
}

func TestDepthReasonsOfARangeAreFolded(t *testing.T) {
	parallelTest(t)
	got := foldDepthReasons("seed limit 5 reached; depth limit 3 reached, and 12 node(s) at the limit were not expanded (×3); " +
		"depth limit 3 reached, and 223 node(s) at the limit were not expanded; other")
	want := "seed limit 5 reached; depth limit 3 reached from 4 changed symbols, and up to 223 node(s) at the limit were not expanded for one of them; other"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	one := "depth limit 3 reached, and 12 node(s) at the limit were not expanded (×3)"
	if foldDepthReasons(one) != one {
		t.Errorf("a single reason changed: %q", foldDepthReasons(one))
	}
	us := foldFrontiers([]impact.Unknown{
		{Kind: impact.UnknownUnexpandedFrontier, Detail: "a", Count: 12},
		{Kind: impact.UnknownUnboundName, Detail: "b", Count: 1},
		{Kind: impact.UnknownUnexpandedFrontier, Detail: "c", Count: 223},
	})
	if len(us) != 2 || us[0].Count != 223 || !strings.Contains(us[0].Detail, "223 node(s)") || us[1].Detail != "b" {
		t.Errorf("folded unknowns: %+v", us)
	}
}
