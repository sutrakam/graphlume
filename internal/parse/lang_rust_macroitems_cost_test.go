package parse

import (
	"strings"
	"testing"
	"time"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// TestRustMacroItemsAreReadInLinearTime: four times the tokens may not cost
// much more than four times the time, whatever a file repeats.
func TestRustMacroItemsAreReadInLinearTime(t *testing.T) {
	lang := grammars.RustLanguage()
	for name, src := range map[string]func(n int) string{
		"functions with no body": func(n int) string { return "m! { " + strings.Repeat("fn a() ", n) + "}" },
		"one impl of many": func(n int) string {
			return "m! { " + strings.Repeat("x ", 4*n) + "impl T { " + strings.Repeat("fn a() {} ", n) + "} }"
		},
		"many blocks":      func(n int) string { return "m! { " + strings.Repeat("impl T { fn a() {} } ", n) + "}" },
		"many parentheses": func(n int) string { return "m! { " + strings.Repeat("( fn a() {} ) ", n) + "}" },
		"many qualifiers": func(n int) string {
			return "m! { " + strings.Repeat("const ", 6*n) + strings.Repeat("fn a() {} ", n) + "}"
		},
		"deep trees": func(n int) string {
			d := min(n/20, 400)
			return "m! " + strings.Repeat("{ fn a() ", d) + strings.Repeat("x ", 4*n) + strings.Repeat("}", d)
		},
	} {
		cost := func(n int) time.Duration {
			code := []byte(src(n))
			tree, err := ts.NewParser(lang).Parse(code)
			if err != nil {
				t.Fatal(err)
			}
			best := time.Hour
			for range 3 {
				start := time.Now()
				tags := appendRustMacroTags(tree.RootNode(), lang, code, nil)
				rustMacroMembers(tree.RootNode(), lang, "a.rs", code, tags)
				best = min(best, time.Since(start))
			}
			return best
		}
		small, large := cost(3000), cost(12000)
		t.Logf("%s: %v, then %v for four times the tokens", name, small, large)
		if large > 10*small && large > 100*time.Millisecond {
			t.Errorf("%s: %v grew to %v for four times the tokens", name, small, large)
		}
	}
}
