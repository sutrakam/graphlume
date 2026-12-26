package mcp

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// notedAnswer is 8 rows under the notes an impact answer has in a real
// repository: they are longer than the rows.
func notedAnswer() *Response {
	r := &Response{Summary: "target (a/b.go:1): 3 direct, 5 indirect. Risk moderate (41/100).", IndexRevision: 1, IndexStatus: "ready",
		Reliability: &Reliability{Level: ReliabilityLow, Lead: "most references are unbound."}}
	r.Notes = []string{
		"INCOMPLETE FOR THIS SYMBOL — " + strings.Repeat("a reference that names no definition ", 20),
		"Risk = score = sum(factors), clamped to 0 to 100. " + strings.Repeat("It is not a probability. ", 8),
		"  public_api (+25): The target is exported. Callers outside this repository are not indexed.",
		"  direct_callers (+15): 3 symbol(s) reference the target directly (depth 1).",
		"  observed_tests (-10): 3 of the impacted symbols are test code, so a change here is at least partly guarded.",
		"Certainty medium — " + strings.Repeat("the traversal stopped at a bound ", 14),
		"NOT VISIBLE (unexpanded_frontier): " + strings.Repeat("symbols beyond that boundary are unknown ", 8),
		"NOT VISIBLE (unresolved_references): " + strings.Repeat("a reference the index could not bind ", 8),
		"This is a LOWER BOUND. " + strings.Repeat("Static analysis cannot see every caller. ", 6),
	}
	r.Summary = r.lead() + r.Summary
	for i := range 8 {
		r.Items = append(r.Items, Item{Kind: "function", Name: fmt.Sprintf("fn%02d", i), Path: "a/b.go", Line: i + 1,
			Confidence: "high", Source: "source_code", Why: "depth 1, calls the target"})
	}
	return r
}

// The notes give way to the rows they are about, whatever the budget, and what
// limits trust is still named.
func TestNotesDoNotCrowdOutTheRows(t *testing.T) {
	parallelTest(t)
	last := 0
	for tokens := 300; tokens <= 1100; tokens += 50 {
		r := notedAnswer()
		full := len(r.RenderText())
		r.cutToBudget(tokens)
		text := r.RenderText()
		if n := renderedTokens(text); n > tokens {
			t.Errorf("budget %d: ~%d tokens", tokens, n)
		}
		if len(r.Items) == 0 {
			t.Errorf("budget %d of an answer of ~%d tokens holds no row:\n%s", tokens, full/4, text)
		}
		if len(r.Items) < last {
			t.Errorf("budget %d holds %d rows, a smaller one held %d", tokens, len(r.Items), last)
		}
		last = len(r.Items)
		if !strings.HasPrefix(firstLine(text), leadUnreliable) {
			t.Errorf("budget %d: the marker is gone: %s", tokens, firstLine(text))
		}
		for _, limits := range []string{"INCOMPLETE FOR THIS SYMBOL", "NOT VISIBLE (unexpanded_frontier)", "NOT VISIBLE (unresolved_references)", "This is a LOWER BOUND"} {
			if !strings.Contains(text, limits) {
				t.Errorf("budget %d: %q is no longer said:\n%s", tokens, limits, text)
			}
		}
		if n := len(r.Items); n < 8 && !strings.Contains(text, fmt.Sprintf("%d of 8 rows were cut", 8-n)) {
			t.Errorf("budget %d: %d rows were cut without a word:\n%s", tokens, 8-n, text)
		}
	}
	if last != 8 {
		t.Errorf("budget 1100 holds %d of 8 rows", last)
	}
}

// Notes that are few and short are left as they are when only the rows are too
// many.
func TestShortNotesAreNotFolded(t *testing.T) {
	parallelTest(t)
	r := notedAnswer()
	r.Notes = []string{"One note.", "Another note."}
	for i := range 60 {
		r.Items = append(r.Items, Item{Kind: "function", Name: fmt.Sprintf("more%02d", i), Path: "a/b.go", Line: i + 20, Confidence: "high"})
	}
	r.cutToBudget(500)
	if text := r.RenderText(); !strings.Contains(text, "note: One note.\n") || !strings.Contains(text, "note: Another note.\n") || len(r.Items) < 8 {
		t.Errorf("notes that take little were folded, or too few rows are left:\n%s", text)
	}
}

// The way to the rest of something survives the folding whole.
func TestFoldedNotesKeepHandles(t *testing.T) {
	handle := "The whole output is kept: sandbox_query with sandbox_id=0123456789abcdef0123456789abcdef reads it, by pattern or by lines."
	got := foldNotes([]string{strings.Repeat("long ", 60), handle}, foldedNoteBytes, answerLimit{tokens: 300, arg: "budget"})
	if len(got) != 2 || !slices.Contains(got, handle) || len(got[0]) > 250 {
		t.Errorf("%q", got)
	}
}

// seedNamesakes is a target with 24 callers and many calls of its name that
// are bound to nothing, so that its answers carry their full set of notes.
func seedNamesakes(ctx context.Context, reg *registry.Registry, runID int64) {
	names := make([]string, 24)
	for i := range names {
		names[i] = fmt.Sprintf("caller%02d", i)
	}
	seedFanNames(ctx, reg, runID, names)
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	for i := range 16 {
		f := model.File{Path: fmt.Sprintf("other%02d/x.go", i), Language: "go", ContentHash: fmt.Sprint("o", i), ParseStatus: "ok"}
		fid, _ := w.AddFile(ctx, &f)
		s := model.Symbol{FileID: fid, Kind: model.KindFunction, Name: "target", FQN: fmt.Sprintf("other%02d.target", i), Exported: true,
			Range:      model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 5}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		_, _ = w.AddSymbol(ctx, &s)
	}
	_ = w.Flush(ctx)
	_ = w.Close()
}

// Through the server: a small budget holds a row, or names one that does.
func TestASmallBudgetHoldsARow(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedNamesakes, withProfile(config.MCPCompact), textOnlyWire)
	named := regexp.MustCompile(`repeat the call with budget=(\d+) or more`)
	for _, action := range []string{"callers", "impact"} {
		for _, budget := range []int{200, 300, 400, 500, 700} {
			args := map[string]any{"action": action, "name": "target", "path": "svc/fan.go", "budget": budget, "fresh": true}
			text := resultText(callTool(t, fs.sess, "graphlume", args))
			if len(rowLines(text)) > 0 {
				checkBudget(t, fmt.Sprint(action, budget), text, budget)
				continue
			}
			if budget >= 400 {
				t.Errorf("%s: budget %d holds no row:\n%s", action, budget, text)
				continue
			}
			m := named.FindStringSubmatch(text)
			if m == nil {
				t.Errorf("%s: budget %d holds no row and names no budget that would:\n%s", action, budget, text)
				continue
			}
			args["budget"], _ = strconv.Atoi(m[1])
			if text = resultText(callTool(t, fs.sess, "graphlume", args)); len(rowLines(text)) == 0 {
				t.Errorf("%s: budget=%v, the one it named, holds no row either:\n%s", action, args["budget"], text)
			}
		}
	}
}
