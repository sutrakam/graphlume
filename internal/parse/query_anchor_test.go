package parse

import (
	"strings"
	"testing"
)

func TestUncapturedBeforeAnchorFindsTheStep(t *testing.T) {
	q := `
(function_declaration (function_attribute) . (identifier) @name) @definition.function
(function_declaration (function_attribute) @_a . (identifier) @name) @definition.function
(ERROR "fun" . (identifier) @name @definition.function) ; a "comment" (x) . (y)
(x . (y)* . (z) @c)
(a (b) (#eq? @c "d") . field: (c) @c)
(a [(b) (c)] . (d) @d)
(a (b (c) @c) . (d) @d)
`
	var got []string
	for _, s := range uncapturedBeforeAnchor(q) {
		got = append(got, s.text)
	}
	want := []string{"(function_attribute)", `"fun"`, "(y)", "(b)", "[(b) (c)]"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q, want %q", got, want)
	}
	rewritten := captureAnchoredSteps(q)
	for _, w := range []string{
		"(function_attribute) @_anchored . (identifier)",
		`"fun" @_anchored . (identifier)`,
		"(y)* @_anchored . (z)",
		`(b) @_anchored (#eq?`,
		"[(b) (c)] @_anchored . (d)",
	} {
		if !strings.Contains(rewritten, w) {
			t.Errorf("rewritten query lacks %q:\n%s", w, rewritten)
		}
	}
	if left := uncapturedBeforeAnchor(rewritten); len(left) != 0 {
		t.Errorf("still uncaptured after the rewrite: %v", left)
	}
}

// A step with no capture before an anchor is tried at every child it
// matches: the name after the second of two attributes is found.
func TestAnAnchorAfterAnUncapturedStepHoldsAtEveryChild(t *testing.T) {
	res := parse(t, "a.ha", "@fini @symbol(\"x\") fn two_attributes() void = void;\n")
	found := false
	for _, s := range res.Symbols {
		if s.Name == "two_attributes" {
			found = true
		}
	}
	if !found {
		t.Fatalf("two_attributes not extracted: %+v", res.Symbols)
	}
}
