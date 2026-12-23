package pipeline

import (
	"reflect"
	"testing"
)

// Packages: core (interface Store with Get), impl (implements Store, imports
// core), api (imports impl), cli (imports api), use (calls through core.Store,
// imports core), other (unrelated).
func scopeFixture() []GoPackage {
	return []GoPackage{
		{Dir: "core", ImportPath: "m/core", Files: []string{"core/store.go"}, InterfaceMethods: map[string]bool{"Get": true}},
		{Dir: "impl", ImportPath: "m/impl", Files: []string{"impl/db.go"}, Imports: []string{"m/core"}},
		{Dir: "api", ImportPath: "m/api", Files: []string{"api/h.go"}, Imports: []string{"m/impl"}},
		{Dir: "cli", ImportPath: "m/cli", Files: []string{"cli/main.go"}, Imports: []string{"m/api"}},
		{Dir: "use", ImportPath: "m/use", Files: []string{"use/u.go"}, Imports: []string{"m/core"}},
		{Dir: "other", ImportPath: "m/other", Files: []string{"other/o.go"}},
	}
}

func TestGoTypesScopeTakesReverseImporters(t *testing.T) {
	got := GoTypesScope(scopeFixture(), []string{"impl/db.go"}, nil)
	want := []string{"api/h.go", "cli/main.go", "impl/db.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("scope = %v, want %v", got, want)
	}
}

func TestGoTypesScopeTakesInterfacesAChangedMethodCanSatisfy(t *testing.T) {
	got := GoTypesScope(scopeFixture(), []string{"impl/db.go"}, map[string]bool{"Get": true})
	want := []string{"api/h.go", "cli/main.go", "core/store.go", "impl/db.go", "use/u.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("scope = %v, want %v (core declares Store.Get; use calls through it)", got, want)
	}
}

func TestGoTypesScopeOfAFileInNoKnownPackageIsEverything(t *testing.T) {
	if got := GoTypesScope(scopeFixture(), []string{"new/n.go"}, nil); got != nil {
		t.Fatalf("scope = %v, want nil (check everything): a file in a package the index has not seen", got)
	}
}
