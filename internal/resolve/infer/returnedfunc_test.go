package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// returnedFuncFixture: src/store.ts defines defineStore (line 1) and, nested in
// it, useStore (line 5); src/other.ts has a useStore of its own. src/app.ts
// writes `import { defineStore } from './store'`, `const use =
// defineStore('a')` on line 3 and `use()` on line 4.
func returnedFuncFixture() (map[string][]registry.SymbolIndexEntry, registry.FileRefs) {
	define := def(1, "function", "src/store.ts", "defineStore", 1)
	define.Line = 1
	nested := def(2, "function", "src/store.ts", "useStore", 1)
	nested.Line = 5
	other := def(3, "function", "src/other.ts", "useStore", 2)
	other.Line = 1
	producer := registry.Reference{ID: 1, Name: "defineStore", Kind: "reference.call", ReceiverKind: model.ReceiverBare, Line: 3, Col: 15}
	use := registry.Reference{ID: 2, Name: "use", Kind: "reference.call.indirect", ReceiverKind: model.ReceiverBare, Line: 4, Col: 3, ValueLine: 3, ValueCol: 15}
	return index(define, nested, other), registry.FileRefs{
		FileID: 10, Path: "src/app.ts", Language: "typescript",
		Imports: []registry.Import{{Path: "./store", Alias: ".defineStore"}},
		Symbols: within(99, "src/app.ts", "setup"),
		Refs:    []registry.Reference{producer, use},
	}
}

func returnedFuncResolver(idx map[string][]registry.SymbolIndexEntry, asked *[]string) *Resolver {
	return New(idx, Options{
		Layout: NewLayout([]string{"src/store.ts", "src/other.ts", "src/app.ts"}, []string{"src"}),
		ReturnedFunction: func(language, path, def string, defLine int) (string, int, bool) {
			*asked = append(*asked, language+" "+path+" "+def)
			if path == "src/store.ts" && def == "defineStore" && defLine == 1 {
				return "useStore", 5, true
			}
			return "", 0, false
		},
	})
}

// TestCallOfReturnedFunction: a call through a local initialised by a call of
// defineStore is bound to the function defineStore returns, at the producer's
// confidence; the namesake in another file is not taken.
func TestCallOfReturnedFunction(t *testing.T) {
	idx, fr := returnedFuncFixture()
	var asked []string
	es, outs, _ := resolveOne(t, returnedFuncResolver(idx, &asked), fr)
	got := edgesByLine(es)
	if got[3].dst != 1 || got[3].confidence != model.ConfidenceHigh {
		t.Fatalf("producer: got %+v, want high edge to defineStore", got[3])
	}
	if got[4].dst != 2 || got[4].confidence != model.ConfidenceHigh {
		t.Fatalf("use(): got %+v (asked %v), want high edge to the nested useStore (2)", got[4], asked)
	}
	if outs[2].Resolution != registry.ResolutionResolved {
		t.Fatalf("use(): outcome %+v, want resolved", outs[2])
	}
}

// TestCallOfReturnedFunctionNeedsAllParts: no edge when the producer returns
// nothing known, when the local carries no producer, or when the producer is
// unbound.
func TestCallOfReturnedFunctionNeedsAllParts(t *testing.T) {
	idx, fr := returnedFuncFixture()
	var asked []string
	r := New(idx, Options{
		Layout:           NewLayout([]string{"src/store.ts", "src/other.ts", "src/app.ts"}, []string{"src"}),
		ReturnedFunction: func(string, string, string, int) (string, int, bool) { return "", 0, false },
	})
	if es, _, _ := resolveOne(t, r, fr); edgesByLine(es)[4].dst != 0 {
		t.Errorf("producer returns nothing known: want no edge, got %+v", es)
	}

	idx, fr = returnedFuncFixture()
	fr.Refs[1].ValueLine, fr.Refs[1].ValueCol = 0, 0
	if es, _, _ := resolveOne(t, returnedFuncResolver(idx, &asked), fr); edgesByLine(es)[4].dst != 0 {
		t.Errorf("no producer: want no edge, got %+v", es)
	}

	idx, fr = returnedFuncFixture()
	delete(idx, "defineStore")
	if es, _, _ := resolveOne(t, returnedFuncResolver(idx, &asked), fr); edgesByLine(es)[4].dst != 0 {
		t.Errorf("unbound producer: want no edge, got %+v", es)
	}
}
