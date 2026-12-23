package mcp

import (
	"strings"
	"testing"
)

// A max_tokens outside the range a pack is assembled for is said, not
// silently raised (E2E D11).
func TestContextBudgetSaysWhenMaxTokensIsClamped(t *testing.T) {
	parallelTest(t)
	for tokens, want := range map[int]string{500: "sized for 1000", 1: "sized for 1000", 90000: "sized for 64000", 2000: ""} {
		b, note := contextBudget(taskContextArgs{MaxTokens: tokens}, 50)
		if b.MaxTokensEstimate != clampContextTokens(tokens) {
			t.Errorf("max_tokens %d: budget %d", tokens, b.MaxTokensEstimate)
		}
		if want == "" && note != "" || want != "" && !strings.Contains(note, want) {
			t.Errorf("max_tokens %d: note %q, want %q", tokens, note, want)
		}
	}
}

// A cut answer with no page to read on says how to reach the cut rows.
func TestACutAnswerWithNoPageSaysHowToReachTheRest(t *testing.T) {
	parallelTest(t)
	r := &Response{Omitted: &Omission{Count: 3}}
	if c, _ := r.rowsWithheld(); !strings.Contains(c, "no page follows") {
		t.Errorf("no cursor: %q", c)
	}
	r.NextCursor = "abc"
	if c, _ := r.rowsWithheld(); strings.Contains(c, "no page follows") {
		t.Errorf("with a cursor: %q", c)
	}
}
