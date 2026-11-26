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
