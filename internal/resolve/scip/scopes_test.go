package scip

import (
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"
)

// TestEnclosingPrefersTheInnerOfTwoScopesStartingTogether: an outer extent
// that starts where an inner definition does (an export or decorator around a
// definition) must not shadow the inner one, whichever FQN sorts first.
func TestEnclosingPrefersTheInnerOfTwoScopesStartingTogether(t *testing.T) {
	r := func(sl, sc, el, ec int32) scippb.Range {
		return scippb.Range{Start: scippb.Position{Line: sl, Character: sc}, End: scippb.Position{Line: el, Character: ec}}
	}
	idx := buildScopes([]*definition{
		// "a" sorts before "z", so a tie broken by FQN alone put the inner
		// scope first, and the backward scan met the outer one.
		{fqn: "a-inner", enclosing: r(1, 0, 5, 1), hasBody: true},
		{fqn: "z-outer", enclosing: r(1, 0, 20, 1), hasBody: true},
	})
	if got := idx.enclosing(scippb.Position{Line: 3, Character: 2}); got != "a-inner" {
		t.Errorf("enclosing(3:2) = %q, want the inner scope a-inner", got)
	}
	if got := idx.enclosing(scippb.Position{Line: 10, Character: 0}); got != "z-outer" {
		t.Errorf("enclosing(10:0) = %q, want z-outer", got)
	}
}
