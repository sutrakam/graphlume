package bench

import (
	"testing"

	devctx "github.com/sutrakam/graphlume/internal/context"
	"github.com/sutrakam/graphlume/internal/registry"
)

func TestExpectNoneNegativeControls(t *testing.T) {
	c := Case{ID: "neg-ctx", Task: "nonexistent feature", ExpectNone: true}
	if err := Validate([]Case{c}); err != nil {
		t.Fatalf("expected ExpectNone case to validate, got %v", err)
	}
	if r := Score(c, devctx.Pack{}); !r.Passed {
		t.Fatalf("expected empty pack to pass ExpectNone, got %+v", r)
	}
	if r := Score(c, devctx.Pack{Items: []devctx.Item{{Name: "spurious"}}}); r.Passed {
		t.Fatalf("expected non-empty pack to fail ExpectNone")
	}

	lc := LookupCase{ID: "neg-lookup", Query: "TotallyMissingSymbolXYZ", Class: "negative", ExpectNone: true}
	if err := ValidateLookup([]LookupCase{lc}); err != nil {
		t.Fatalf("expected ExpectNone lookup case to validate, got %v", err)
	}
	if r := ScoreLookup(lc, nil, "none"); !r.Passed {
		t.Fatalf("expected 0 hits to pass ExpectNone, got %+v", r)
	}
	if r := ScoreLookup(lc, []registry.SymbolHit{{FQN: "a.go:Spurious"}}, "fuzzy"); r.Passed {
		t.Fatalf("expected non-empty hits to fail ExpectNone")
	}
}
