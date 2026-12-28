package mcp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestAFilterThatMatchesNoFileIsNotAnEmptyAnswer: a mistyped folder or language
// gave "0 caller(s) ... the lexical scan agrees", which reads as proof that
// nothing is there (audit F1). Nothing was looked at.
func TestAFilterThatMatchesNoFileIsNotAnEmptyAnswer(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedScoped)
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
		want []string
	}{
		"callers":   {"callers", map[string]any{"name": "Charge", "within": "biling/"}, []string{`"biling/"`, "billing/"}},
		"refs":      {"references", map[string]any{"name": "Charge", "within": "src/billing"}, []string{`"src/billing"`, "billing/"}},
		"symbol":    {"symbol", map[string]any{"name": "Charge", "within": "bilings"}, []string{`"bilings"`, "billing/"}},
		"listing":   {"symbol", map[string]any{"within": "biling"}, []string{"billing/"}},
		"search":    {"search", map[string]any{"query": "Charge", "within": "biling"}, []string{"billing/"}},
		"context":   {"context", map[string]any{"task": "change how Charge works", "within": "biling"}, []string{"billing/"}},
		"endpoints": {"endpoints", map[string]any{"within": "biling"}, []string{"billing/"}},
		"case":      {"endpoints", map[string]any{"within": "Billing"}, []string{`"Billing"`, "billing/"}},
		"tables":    {"tables", map[string]any{"within": "biling"}, []string{"billing/"}},
		"language":  {"search", map[string]any{"query": "Charge", "lang": "golang"}, []string{`"golang"`, "lang=go"}},
		"no such":   {"search", map[string]any{"query": "Charge", "lang": "cobol"}, []string{`"cobol"`, "go"}},
	} {
		text, res := answer(t, sess, tc.tool, tc.args)
		if res.IsError {
			t.Errorf("%s: a filter that matches nothing is guidance, not a failure:\n%s", name, text)
			continue
		}
		if first := firstLine(text); !strings.HasPrefix(first, leadUnknown+" — ") || !strings.Contains(first, "no indexed file is") {
			t.Errorf("%s: first line = %q", name, first)
		}
		for _, w := range tc.want {
			if !strings.Contains(text, w) {
				t.Errorf("%s does not say %q:\n%s", name, w, text)
			}
		}
		if strings.Contains(text, "scan agrees") {
			t.Errorf("%s: a scan of no file agrees with nothing:\n%s", name, text)
		}
	}
	// A filter that matches files and an answer that is empty is a real zero.
	for _, args := range []map[string]any{
		{"name": "Charge", "within": "auth/"}, {"name": "Charge", "within": "./auth"}, {"name": "Charge", "within": "auth/c.go"},
	} {
		if text, _ := answer(t, sess, "callers", args); strings.Contains(text, "no indexed file") {
			t.Errorf("%v: a folder the index holds is said to match nothing:\n%s", args, text)
		}
	}
}

// TestAMistypedConfidenceIsTheCallersError: min_confidence=hgih was answered
// "GraphLume failed internally", so the agent reported a fault instead of
// fixing the word (audit F2).
func TestAMistypedConfidenceIsTheCallersError(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedMixedConfidence)
	for name, takesIt := range minConfidenceSurface {
		if !takesIt {
			continue
		}
		text, res := answer(t, sess, name, argsFor(t, name, map[string]any{"min_confidence": "hgih"}))
		if !res.IsError || !strings.Contains(text, "error_code: invalid_argument") || strings.Contains(text, "failed internally") {
			t.Errorf("%s: a mistyped tier is not reported as an argument error:\n%s", name, text)
		}
		if !strings.Contains(text, `"hgih"`) {
			t.Errorf("%s does not name the value it refused:\n%s", name, text)
		}
	}
	text, _ := answer(t, sess, "impact", map[string]any{"symbol": "Target", "hub_degree_limit": -1})
	if !strings.Contains(text, "error_code: invalid_argument") {
		t.Errorf("a negative hub_degree_limit is not an argument error:\n%s", text)
	}
}

// TestAPageIsNotAGap: a well-covered list with more pages opened INCOMPLETE, the
// word that says the index does not know everything, so it was read past where
// it mattered (audit F3).
func TestAPageIsNotAGap(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, manyCallers)
	text := mustAnswer(t, fs, "callers", map[string]any{"name": "cn"})
	first := firstLine(text)
	if !strings.HasPrefix(first, "Rows 1-25 of 180 are shown. ") {
		t.Errorf("first line = %q", first)
	}
	for _, not := range []string{leadIncomplete, "known to be incomplete", "could not be attributed"} {
		if strings.Contains(text, not) {
			t.Errorf("a page of a complete list says %q:\n%s", not, text)
		}
	}
	// It is still not the whole list.
	if !strings.Contains(text, "verdict: incomplete") || !strings.Contains(text, "read on with offset before concluding") {
		t.Errorf("the answer does not say to read on:\n%s", text)
	}
	// A real gap keeps the word, and the rows shown.
	r := &Response{Summary: "3.", Page: &Page{Returned: 3, Total: 9, NextOffset: 3},
		Reliability: &Reliability{Level: ReliabilityIncomplete, Lead: "2 are unbound."}}
	if lead := r.lead(); !strings.HasPrefix(lead, leadIncomplete+" — 2 are unbound; rows 1-3 of 9 are shown. ") {
		t.Errorf("lead = %q", lead)
	}
}

// manyDefinitions is 73 functions in one folder, two pages and more.
func manyDefinitions(b *indexBuilder) {
	for i := range 73 {
		b.file(fmt.Sprintf("many/f%02d.go", i), "go", 10, typ(fmt.Sprintf("Thing%02d", i), model.KindFunction, 1, 5))
	}
	b.file("other/x.go", "go", 10, typ("Other", model.KindFunction, 1, 5))
}

// TestAListingGivesTheRealTotal: 73 definitions were "rows 1-50 of 51", the
// total being the last row read plus one (audit F4).
func TestAListingGivesTheRealTotal(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, manyDefinitions)
	text := mustAnswer(t, fs, "symbol", map[string]any{"within": "many/"})
	if !strings.Contains(firstLine(text), "1-50 of 73") {
		t.Errorf("listing: %q", firstLine(text))
	}
	// Where the matches are not counted, no total is made up.
	for _, match := range []string{"prefix", "fuzzy"} {
		text := mustAnswer(t, fs, "symbol", map[string]any{"name": "Thing", "match": match})
		if strings.Contains(text, " of 51") || !strings.Contains(text, "more follow") || !strings.Contains(text, "offset=50") {
			t.Errorf("%s gives a total nobody counted, or no way on:\n%s", match, text)
		}
	}
}

// TestContextDoesNotClaimThereIsNoGap: every pack of high-confidence links was
// "strong ... no gap is known", also when it named none of the task's files
// (audit A7). The tiers grade the links; nothing grades the choice.
func TestContextDoesNotClaimThereIsNoGap(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, passedByName)
	text := mustAnswer(t, fs, "context", map[string]any{"task": "change what respond and callback return"})
	for _, not := range []string{"no gap is known", "verdict: strong", "verdict: proven", "Safe to act on"} {
		if strings.Contains(text, not) {
			t.Errorf("context says %q of a ranked selection:\n%s", not, text)
		}
	}
	if !strings.Contains(text, "not every place the task needs") {
		t.Errorf("context does not say what its list is:\n%s", text)
	}
}

// pattern's within is the start of a path: "a" matches a.go, and one that
// starts no path is said to match nothing.
func TestAPatternPrefixThatStartsNoPathIsSaid(t *testing.T) {
	parallelTest(t)
	sess, _ := patternServer(t, false)
	text, _ := callPattern(t, sess, map[string]any{"query": "os.Remove($P);", "lang": "go", "within": "b.g"})
	if first := firstLine(text); !strings.HasPrefix(first, leadUnknown+" — no indexed file is") || !strings.Contains(first, `"b.g"`) {
		t.Errorf("first line = %q", first)
	}
	text, _ = callPattern(t, sess, map[string]any{"query": "os.Nothing($P);", "lang": "go", "within": "a."})
	if strings.Contains(text, "no indexed file") {
		t.Errorf("a prefix that files start with is said to match nothing:\n%s", text)
	}
}
