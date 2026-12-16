package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestThisCallBindsSiblingObjectMethod: `this.setFoo()` written in a method
// of an object literal (no class encloses it) binds to the method of that
// name declared beside it, in the same scope of the same file, though other
// files declare members of the name too. Two such methods in that scope are a
// choice the rule does not make.
func TestThisCallBindsSiblingObjectMethod(t *testing.T) {
	combined := def(1, "method", "src/a.ts", "useStore.<locals>.combined", 10)
	setFoo := def(2, "method", "src/a.ts", "useStore.<locals>.setFoo", 10)
	elsewhere := def(3, "method", "src/b.ts", "Other.setFoo", 11)
	otherScope := def(4, "method", "src/a.ts", "useOther.<locals>.setFoo", 10)
	fr := registry.FileRefs{
		FileID: 10, Path: "src/a.ts", Language: "typescript",
		Symbols: []registry.EnclosingSymbol{{ID: 1, Name: "combined", StartLine: 40, EndLine: 45, FQN: combined.FQN, Kind: "method"}},
		Refs:    []registry.Reference{callRef(1, "setFoo", model.ReceiverSelf, "this", 42)},
	}
	layout := NewLayout([]string{"src/a.ts", "src/b.ts"}, []string{"src"})
	es, _, _ := resolveOne(t, New(index(combined, setFoo, elsewhere, otherScope), Options{Layout: layout}), fr)
	if b := edgesByLine(es)[42]; b.dst != 2 || b.confidence != model.ConfidenceMedium {
		t.Errorf("this.setFoo(): got %+v, want a medium edge to the sibling (2)", b)
	}

	twin := def(5, "method", "src/a.ts", "useStore.<locals>.setFoo", 10)
	es, _, _ = resolveOne(t, New(index(combined, setFoo, twin, elsewhere), Options{Layout: layout}), fr)
	if b := edgesByLine(es)[42]; b.dst == 2 || b.dst == 5 {
		t.Errorf("two siblings of the name: got %+v, want no sibling chosen", b)
	}
}
