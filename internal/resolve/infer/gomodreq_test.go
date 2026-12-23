package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestGoRequireOfAnotherModuleIsNotExternal: a repository whose example
// directory is a module of its own, requiring the root module by its path,
// does not make the root package a dependency for the root module's own
// packages. `chi.NewRouter()` in middleware/ of github.com/x/chi/v5 binds to
// the root package's function; in the example module, which requires it, the
// import is the dependency.
func TestGoRequireOfAnotherModuleIsNotExternal(t *testing.T) {
	fn := def(1, "function", "chi.go", "NewRouter", 3)
	fn.Exported = true
	idx := index(fn)
	files := []string{"go.mod", "chi.go", "middleware/a_test.go", "_examples/rest/go.mod", "_examples/rest/main.go"}
	imp := registry.Import{Path: "github.com/x/chi/v5"}
	run := func(from string) int {
		l := NewLayout(files, []string{"github.com/x/chi/v5"})
		l.SetDependencyManifests(map[string][]string{"github.com/x/chi/v5": {"_examples/rest/go.mod"}})
		r := New(idx, Options{Layout: l})
		es, _, _ := resolveOne(t, r, registry.FileRefs{
			FileID: 10, Path: from, Language: "go", Imports: []registry.Import{imp},
			Symbols: within(99, from, "T"),
			Refs:    []registry.Reference{callRef(1, "NewRouter", model.ReceiverName, "chi", 5)},
		})
		return len(es)
	}
	if n := run("middleware/a_test.go"); n != 1 {
		t.Errorf("root module's own package treated as a dependency: %d edges", n)
	}
	if n := run("_examples/rest/main.go"); n != 0 {
		t.Errorf("the requiring module's import bound into the repository: %d edges", n)
	}
}
