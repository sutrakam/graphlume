package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestDestructuredAliasIsMedium: `const { assign } = Object` and `assign(x)`
// in the same file bind to the declaration, at medium (model.Symbol.Alias).
// A constant that is not an alias keeps high.
func TestDestructuredAliasIsMedium(t *testing.T) {
	alias := def(1, "constant", "src/store.ts", "assign", 10)
	alias.Alias = true
	got := def(2, "constant", "src/store.ts", "got", 10)
	fr := registry.FileRefs{
		FileID: 10, Path: "src/store.ts", Language: "typescript",
		Symbols: within(99, "src/store.ts", "setup"),
		Refs: []registry.Reference{
			callRef(1, "assign", model.ReceiverBare, "", 3),
			callRef(2, "got", model.ReceiverBare, "", 4),
		},
	}
	r := New(index(alias, got), Options{Layout: NewLayout([]string{"src/store.ts"}, []string{"src"})})
	es, _, _ := resolveOne(t, r, fr)
	by := edgesByLine(es)
	if by[3].dst != 1 || by[3].confidence != model.ConfidenceMedium {
		t.Errorf("assign(): got %+v, want a medium edge to the alias", by[3])
	}
	if by[4].dst != 2 || by[4].confidence != model.ConfidenceHigh {
		t.Errorf("got(): got %+v, want a high edge to the constant", by[4])
	}
}
