package parse

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Headings were stored as packages: 175 of pay-core's 673 "definitions" and
// 29,864 of the private corpus's were section titles (audit W-14).
func TestMarkdownHeadingsAreHeadings(t *testing.T) {
	res := parseSource(t, "markdown", "guide.md", "# Guide\n\nText.\n\nSetext\n======\n")
	got := map[string]model.EntityKind{}
	for _, s := range res.Symbols {
		got[s.Name] = s.Kind
	}
	if got["Guide"] != model.KindHeading || got["Setext"] != model.KindHeading {
		t.Fatalf("kinds: %v", got)
	}
}
