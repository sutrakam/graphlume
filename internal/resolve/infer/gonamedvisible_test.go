package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestGoNamedAfterTypeOutOfReach: `handler.ServeHTTP()` written in package
// middleware, on a local named after a type `Handler` that only an example's
// main package declares, is not high: neither the file's own package nor any
// package it imports declares the type, so the name is all that ties them.
// Nor is it in the type's own package or a file importing that package: an
// exported method of a value named handler may be another package's type's. An
// unexported one cannot, and keeps the tier. The only member of a name is low
// where the type is out of reach.
func TestGoNamedAfterTypeOutOfReach(t *testing.T) {
	m := def(1, "method", "examples/custom/main.go", "Handler.ServeHTTP", 3)
	m.Exported = true
	own := def(2, "method", "examples/custom/main.go", "Handler.serve", 9)
	idx := index(m, own)
	files := []string{"go.mod", "examples/custom/main.go", "examples/custom/b.go", "middleware/a_test.go", "web/handler.go", "web/x.go"}
	call := func(name, receiver, from string, imports ...registry.Import) (int, model.Confidence) {
		r := New(idx, Options{Layout: NewLayout(files, nil)})
		es, _, _ := resolveOne(t, r, registry.FileRefs{
			FileID: 10, Path: from, Language: "go", Imports: imports,
			Symbols: within(99, from, "T"),
			Refs:    []registry.Reference{callRef(1, name, model.ReceiverValue, receiver, 5)},
		})
		if len(es) == 0 {
			return 0, ""
		}
		return len(es), es[0].Confidence
	}
	run := func(from string, imports ...registry.Import) (int, model.Confidence) {
		return call("ServeHTTP", "handler", from, imports...)
	}
	if _, c := run("middleware/a_test.go"); c == model.ConfidenceHigh {
		t.Errorf("type of an unrelated package bound at high")
	}
	if n, c := run("examples/custom/b.go"); n != 1 || c != model.ConfidenceMedium {
		t.Errorf("same package: %d %s", n, c)
	}
	if n, c := run("web/x.go", registry.Import{Path: "example.com/m/examples/custom"}); n != 1 || c != model.ConfidenceMedium {
		t.Errorf("imported package: %d %s", n, c)
	}
	if n, c := call("serve", "handler", "examples/custom/b.go"); n != 1 || c != model.ConfidenceHigh {
		t.Errorf("unexported method: %d %s", n, c)
	}
	for from, want := range map[string]model.Confidence{"examples/custom/b.go": model.ConfidenceMedium, "middleware/a_test.go": model.ConfidenceLow} {
		if n, c := call("ServeHTTP", "x", from); n != 1 || c != want {
			t.Errorf("the only member, from %s: %d %s, want %s", from, n, c, want)
		}
	}
}
