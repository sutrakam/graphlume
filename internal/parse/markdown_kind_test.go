package parse

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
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

// A credential in a heading was stored as the symbol's name and printed by
// symbol, query, outline and export, while the file text was redacted (CLI
// end-to-end IN-D2: 25 of 25 fake credentials in headings leaked).
func TestMarkdownHeadingNameIsRedacted(t *testing.T) {
	token := "ghp_" + "ZZ9k3T0kenQ9x7Zr2Lm8Vb5Ny1Wc6Dj3Hs0Pa"
	src := "## Rotate " + token + " now\n\nText.\n\nKey " + token + "\n------\n\n# Plain title\n"
	res := parseSource(t, "markdown", "NOTES.md", src)
	var names []string
	for _, s := range res.Symbols {
		names = append(names, s.Name)
		if strings.Contains(s.Name, token) || strings.Contains(s.Name, "ZZ9k3T0ken") {
			t.Errorf("heading name holds the credential: %q", s.Name)
		}
	}
	want := map[string]bool{"Rotate [REDACTED:github-token] now": false, "Key [REDACTED:github-token]": false, "Plain title": false}
	for _, n := range names {
		if _, ok := want[n]; ok {
			want[n] = true
		}
	}
	for n, seen := range want {
		if !seen {
			t.Errorf("no heading named %q in %q", n, names)
		}
	}
}
