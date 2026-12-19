package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestElixirModulePassedByFullNameBindsAtMedium: `action_fallback
// ShopWeb.FallbackController` names a module, which the index holds as a
// package. The one module of that full name is the one meant, at medium:
// only the name was read. Two modules of the name bind nothing, and a class
// of another language is not a module.
func TestElixirModulePassedByFullNameBindsAtMedium(t *testing.T) {
	const file = "lib/shop_web/cart_controller.ex"
	mod := func(id int64, path string) registry.SymbolIndexEntry {
		e := def(id, string(model.KindPackage), path, "ShopWeb.FallbackController", id)
		e.Name, e.Language, e.Exported = "ShopWeb.FallbackController", "elixir", true
		return e
	}
	run := func(idx map[string][]registry.SymbolIndexEntry) ([]model.Edge, registry.RefOutcome) {
		r := New(idx, Options{Layout: NewLayout([]string{file}, nil)})
		es, outs, _ := resolveOne(t, r, registry.FileRefs{
			FileID: 10, Path: file, Language: "elixir",
			Symbols: within(99, file, "ShopWeb.CartController"),
			Refs:    []registry.Reference{{ID: 1, Name: "ShopWeb.FallbackController", Kind: "reference.type", Line: 5}},
		})
		return es, outs[1]
	}

	es, _ := run(index(mod(1, "lib/shop_web/fallback_controller.ex")))
	if len(es) != 1 || es[0].DstID != 1 || es[0].Kind != model.EdgeReferences || es[0].Confidence != model.ConfidenceMedium {
		t.Fatalf("the module passed by name is referenced at medium, got %+v", es)
	}

	es, _ = run(index(mod(1, "lib/a/fallback_controller.ex"), mod(2, "lib/b/fallback_controller.ex")))
	if len(es) != 0 {
		t.Errorf("two modules of one name bound: %+v", es)
	}

	other := def(3, string(model.KindPackage), "pkg/x.go", "ShopWeb.FallbackController", 3)
	other.Name, other.Exported = "ShopWeb.FallbackController", true
	es, out := run(index(other))
	if len(es) != 0 || out.Resolution == registry.ResolutionResolved {
		t.Errorf("a package of another language is no Elixir module: %+v %+v", es, out)
	}
}
