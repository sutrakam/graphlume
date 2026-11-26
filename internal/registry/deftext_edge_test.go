package registry

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// A minified file holds every definition on one line. Definition text is cut
// by line, so each of N definitions on that line gets a copy of the whole
// line, run through ExpandIdentifiers and stored in the FTS table: O(N x L)
// time and rows. A 590 KB one-line JS file of 20,000 functions (not named
// *.min.js, so not excluded) did not finish `graphlume index` in 13 minutes;
// see the edge findings. The text kept for all definitions of a file must stay
// within a small multiple of the file's size.
func TestEdgeDefinitionTextOfAOneLineFileIsBounded(t *testing.T) {
	const n = 2000
	var b strings.Builder
	spans := make([]DefinitionSpan, 0, n)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "function f%d(){return %d};", i, i)
		spans = append(spans, DefinitionSpan{ID: int64(i + 1), Name: fmt.Sprintf("f%d", i), Start: 1, End: 1})
	}
	content := b.String()
	start := time.Now()
	texts := definitionTexts(content, spans)
	took := time.Since(start)
	total := 0
	for _, s := range texts {
		total += len(s)
	}
	t.Logf("%d definitions on one %d-byte line: %d bytes of definition text in %s", n, len(content), total, took)
	if limit := 8 * len(content); total > limit {
		t.Fatalf("definition text for one %d-byte line is %d bytes (%.0fx the file); want at most %d",
			len(content), total, float64(total)/float64(len(content)), limit)
	}
}

// With the parser's columns, each definition on a shared line keeps exactly
// its own body: no neighbour's words, and the whole of its own.
func TestDefinitionTextUsesColumnsOnASharedLine(t *testing.T) {
	content := "function alpha(){return betaHelper()};function gamma(){return deltaValue}"
	split := strings.Index(content, "function gamma")
	spans := []DefinitionSpan{
		{ID: 1, Name: "alpha", Start: 1, End: 1, StartCol: 0, EndCol: split},
		{ID: 2, Name: "gamma", Start: 1, End: 1, StartCol: split, EndCol: len(content)},
	}
	texts := definitionTexts(content, spans)
	if !strings.Contains(texts[0], "helper") || strings.Contains(texts[0], "delta") {
		t.Fatalf("alpha's text = %q, want its own body only", texts[0])
	}
	if !strings.Contains(texts[1], "delta") || strings.Contains(texts[1], "helper") {
		t.Fatalf("gamma's text = %q, want its own body only", texts[1])
	}
}

// The cap falls on the longest bodies first: a short definition next to a
// huge one keeps all of its words.
func TestDefinitionTextCapSparesShortBodies(t *testing.T) {
	long := strings.Repeat("filler ", 4000)
	content := "short(){return uniqueWord}\n" + long
	spans := []DefinitionSpan{{ID: 1, Name: "short", Start: 1, End: 1}}
	for i := 0; i < 50; i++ {
		spans = append(spans, DefinitionSpan{ID: int64(i + 2), Name: fmt.Sprintf("g%d", i), Start: 1, End: 2})
	}
	texts := definitionTexts(content, spans)
	if !strings.Contains(texts[0], "unique") {
		t.Fatalf("the short definition lost its body: %q", texts[0])
	}
}

// The spelling internal/analyze uses for a file's top-level caller; its
// TestFileCallerSpelling pins the same string.
func TestFileCallerSpelling(t *testing.T) {
	if got := FileCallerFQN("svc/a.js"); got != "svc/a.js:(top level of svc/a.js)" {
		t.Fatalf("FileCallerFQN = %q", got)
	}
}
