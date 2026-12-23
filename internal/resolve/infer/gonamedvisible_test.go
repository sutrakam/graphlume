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
// The same receiver in the type's own package, or in a file importing that
// package, keeps the tier.
func TestGoNamedAfterTypeOutOfReach(t *testing.T) {
	m := def(1, "method", "examples/custom/main.go", "Handler.ServeHTTP", 3)
	m.Exported = true
	idx := index(m)
	files := []string{"go.mod", "examples/custom/main.go", "examples/custom/b.go", "middleware/a_test.go", "web/handler.go", "web/x.go"}
	run := func(from string, imports ...registry.Import) (int, model.Confidence) {
		r := New(idx, Options{Layout: NewLayout(files, nil)})
		es, _, _ := resolveOne(t, r, registry.FileRefs{
			FileID: 10, Path: from, Language: "go", Imports: imports,
			Symbols: within(99, from, "T"),
			Refs:    []registry.Reference{callRef(1, "ServeHTTP", model.ReceiverValue, "handler", 5)},
		})
		if len(es) == 0 {
			return 0, ""
		}
		return len(es), es[0].Confidence
	}
	if _, c := run("middleware/a_test.go"); c == model.ConfidenceHigh {
		t.Errorf("type of an unrelated package bound at high")
	}
	if n, c := run("examples/custom/b.go"); n != 1 || c != model.ConfidenceHigh {
		t.Errorf("same package: %d %s", n, c)
	}
	if n, c := run("web/x.go", registry.Import{Path: "example.com/m/examples/custom"}); n != 1 || c != model.ConfidenceHigh {
		t.Errorf("imported package: %d %s", n, c)
	}
}
