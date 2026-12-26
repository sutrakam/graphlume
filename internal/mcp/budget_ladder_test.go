package mcp

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// TestShrinkToBudgetNeverCutsABody: a definition too long for the budget is
// shown whole, or as its signature, or as its place, and never in part.
func TestShrinkToBudgetNeverCutsABody(t *testing.T) {
	parallelTest(t)
	const sig = "func Long(id string) error"
	body := sig + " {\n" + strings.Repeat("\tdoSomethingWith(id)\n", 200) + "}"
	answer := func() *Response {
		return &Response{Summary: "Long, whole.", IndexRevision: 1, wholeExcerpt: true,
			Items: []Item{{Kind: "function", Name: "Long", Path: "a.go", Line: 1, EndLine: 202, Excerpt: body}}}
	}
	for _, c := range []struct {
		tokens int
		want   string
		shrunk bool
	}{{0, body, false}, {4000, body, false}, {200, sig, true}, {1, "", true}} {
		r := answer()
		if got := r.shrinkToBudget(c.tokens, sig); got != c.shrunk || r.Items[0].Excerpt != c.want {
			t.Errorf("budget %d: shrunk %v to %q", c.tokens, got, r.Items[0].Excerpt)
		}
		if said := strings.Contains(strings.Join(r.Notes, "\n"), "the whole takes about"); said != c.shrunk {
			t.Errorf("budget %d: the answer says it is cut: %v, want %v", c.tokens, said, c.shrunk)
		}
	}
}

// TestBudgetBoundsEveryActionThatTakesOne: the answers of the reading actions
// stay inside the budget given, and actions without one still refuse it.
func TestBudgetBoundsEveryActionThatTakesOne(t *testing.T) {
	parallelTest(t)
	_, fs := listedToolNames(t, withProfile(config.MCPCompact))
	const budget = 400
	for _, args := range []map[string]any{
		{"action": "symbol", "name": "leaf"},
		{"action": "explore", "name": "leaf"},
		{"action": "references", "name": "leaf"},
		{"action": "batch", "items": []any{
			map[string]any{"action": "callers", "args": map[string]any{"name": "leaf"}},
			map[string]any{"action": "symbol", "args": map[string]any{"name": "leaf", "budget": 300}},
		}},
	} {
		args["budget"] = budget
		got := resultText(callTool(t, fs.sess, "graphlume", args))
		if strings.Contains(got, "error_code") {
			t.Errorf("%v refuses a budget:\n%s", args["action"], got)
		}
		if n := EstimateTokens(int64(len(got))); n > budget {
			t.Errorf("%v: about %d tokens for budget=%d:\n%s", args["action"], n, budget, got)
		}
	}
	if got := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "overview", "budget": budget})); !strings.Contains(got, "reads no budget") {
		t.Errorf("overview took a budget it does not read:\n%s", got)
	}
}
