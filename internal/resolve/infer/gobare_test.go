package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// goBareCall resolves `name()` written bare in encode.go of the module root.
func goBareCall(t *testing.T, idx map[string][]registry.SymbolIndexEntry, imports ...registry.Import) (int, registry.RefOutcome) {
	t.Helper()
	files := []string{"go.mod", "encode.go", "internal/cases.go"}
	r := New(idx, Options{Layout: NewLayout(files, nil)})
	es, outs, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 10, Path: "encode.go", Language: "go", Imports: imports,
		Symbols: within(99, "encode.go", "init"),
		Refs:    []registry.Reference{callRef(1, name0(idx), model.ReceiverBare, "", 5)},
	})
	return len(es), outs[1]
}

func name0(idx map[string][]registry.SymbolIndexEntry) string {
	for n := range idx {
		return n
	}
	return ""
}

// TestGoBareCallNeverLeavesItsPackage: a Go identifier written bare names a
// declaration of its own package (or a dot import's). A function of the same
// name in another package, imported or not, is not what it calls: a held-out
// project's package-level func-typed variable was bound to a test copy of the
// function in an internal package.
func TestGoBareCallNeverLeavesItsPackage(t *testing.T) {
	fn := def(1, "function", "internal/cases.go", "Marshal", 3)
	fn.Exported = true
	idx := index(fn)

	if n, out := goBareCall(t, idx); n != 0 {
		t.Errorf("bare call bound to another package's function with no import: %d edges, %+v", n, out)
	}
	if n, out := goBareCall(t, idx, registry.Import{Path: "example.com/m/internal"}); n != 0 {
		t.Errorf("bare call bound to a function of a package imported by name: %d edges, %+v", n, out)
	}
	// A dot import puts the package's exported names in the file's scope.
	if n, _ := goBareCall(t, idx, registry.Import{Path: "example.com/m/internal", Alias: "."}); n != 1 {
		t.Errorf("bare call into a dot-imported package not bound: %d edges", n)
	}
}
