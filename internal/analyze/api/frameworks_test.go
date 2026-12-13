package api

import (
	"slices"
	"testing"

	"github.com/sutrakam/graphlume/internal/parse"
)

// TestEveryFrameworkNamesItsLanguages: docs/reference/languages.md is built
// from FrameworkLanguages, so a framework added to SupportedFrameworks without
// its languages would vanish from the page.
func TestEveryFrameworkNamesItsLanguages(t *testing.T) {
	grammars := parse.Tiers()
	fl := FrameworkLanguages()
	for _, f := range SupportedFrameworks() {
		langs := fl[f]
		if len(langs) == 0 {
			t.Errorf("%s has no languages in FrameworkLanguages", f)
			continue
		}
		if !slices.IsSorted(langs) {
			t.Errorf("%s languages %v are not sorted", f, langs)
		}
		for _, l := range langs {
			if _, ok := grammars[l]; !ok {
				t.Errorf("%s names %q, which is no grammar `graphlume languages` knows", f, l)
			}
		}
	}
	if len(fl) != len(SupportedFrameworks()) {
		t.Errorf("FrameworkLanguages has %d frameworks, SupportedFrameworks %d", len(fl), len(SupportedFrameworks()))
	}
}
