package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// goComposite resolves a composite literal `T{...}` written in cmd_test.go of
// the module root, parsed as a reference.call.new named T.
func goComposite(t *testing.T, idx map[string][]registry.SymbolIndexEntry, receiver string, imports ...registry.Import) []model.Edge {
	t.Helper()
	files := []string{"go.mod", "cmd.go", "cmd_test.go", "other/types.go"}
	r := New(idx, Options{Layout: NewLayout(files, nil)})
	rk := model.ReceiverBare
	if receiver != "" {
		rk = model.ReceiverScope
	}
	ref := registry.Reference{ID: 1, Name: name0(idx), Kind: "reference.call.new", ReceiverKind: rk, Receiver: receiver, Line: 5}
	es, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 10, Path: "cmd_test.go", Language: "go", Imports: imports,
		Symbols: within(99, "cmd_test.go", "TestRun"),
		Refs:    []registry.Reference{ref},
	})
	return es
}

// TestGoCompositeLiteralInstantiates: `&Command{}` constructs the struct its
// own package declares, the edge the compiler-backed path records as
// INSTANTIATES. A conversion `Command(x)` stays a reference; the literal is
// not one.
func TestGoCompositeLiteralInstantiates(t *testing.T) {
	ty := def(1, "class", "cmd.go", "Command", 3)
	ty.Exported = true
	es := goComposite(t, index(ty), "")
	if len(es) != 1 || es[0].DstID != 1 || es[0].Kind != model.EdgeInstantiates || es[0].Confidence != model.ConfidenceHigh {
		t.Fatalf("composite literal of a same-package struct: %+v", es)
	}

	other := def(2, "class", "other/types.go", "Config", 4)
	other.Exported = true
	if es := goComposite(t, index(other), ""); len(es) != 0 {
		t.Errorf("bare composite literal bound to another package's type: %+v", es)
	}
	es = goComposite(t, index(other), "other", registry.Import{Path: "example.com/m/other"})
	if len(es) != 1 || es[0].Kind != model.EdgeInstantiates {
		t.Errorf("qualified composite literal of an imported package's type: %+v", es)
	}
}
