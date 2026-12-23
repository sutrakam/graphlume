package mcp

import (
	"strings"
	"testing"
)

// limit is an alias of max_files, and max_tokens wins over both.
func TestContextSizeKnobPrecedence(t *testing.T) {
	parallelTest(t)
	const maxItems = 50
	// With no size given, the item cap is the one of the default budget.
	def := budgetForTokens(contextDefaultTokens).MaxFiles
	cases := []struct {
		name      string
		args      taskContextArgs
		wantFiles int
		wantNote  bool
	}{
		{"neither", taskContextArgs{}, def, false},
		{"max_files", taskContextArgs{MaxFiles: 7}, 7, false},
		{"limit alias", taskContextArgs{pageArg: pageArg{Limit: 5}}, 5, false},
		{"max_files beats limit", taskContextArgs{MaxFiles: 7, pageArg: pageArg{Limit: 5}}, 7, false},
		{"clamped", taskContextArgs{pageArg: pageArg{Limit: 9999}}, maxItems, false},
	}
	for _, c := range cases {
		b, note := contextBudget(c.args, maxItems)
		if b.MaxFiles != c.wantFiles || (note != "") != c.wantNote {
			t.Errorf("%s: MaxFiles=%d note=%q", c.name, b.MaxFiles, note)
		}
	}
	// max_tokens wins: the item cap beside it is not applied, and says so.
	want, _ := contextBudget(taskContextArgs{MaxTokens: 30000}, maxItems)
	for _, a := range []taskContextArgs{
		{MaxTokens: 30000, MaxFiles: 3},
		{MaxTokens: 30000, pageArg: pageArg{Limit: 3}},
	} {
		b, note := contextBudget(a, maxItems)
		if b != want || !strings.Contains(note, "max_tokens wins") {
			t.Errorf("%+v: budget %+v note %q", a, b, note)
		}
	}
}
