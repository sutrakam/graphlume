package infer

import (
	"reflect"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// pyTargetsFixture is a small Python repository: two modules named models in
// different packages, two named helpers, a package with an __init__.py, and a
// Go file whose path shares a dotted import's segments.
func pyTargetsFixture() map[string][]registry.SymbolIndexEntry {
	return map[string][]registry.SymbolIndexEntry{
		"Account": {def(1, "class", "shop/models.py", "Account", 101), def(2, "class", "other/models.py", "Account", 102)},
		"Invoice": {def(3, "class", "shop/billing/__init__.py", "Invoice", 103)},
		"h":       {def(4, "function", "shop/api/helpers.py", "h", 104), def(5, "function", "elsewhere/helpers.py", "h", 105)},
		"Models":  {def(6, "type", "shop/models.go", "Models", 106)},
	}
}

// TestPythonImportTargetsFollowDottedModules: the guided lookup and
// OnImportTargets once read a Python module name as an ECMAScript specifier,
// so `from shop.models import Account` was a package called "shop.models"
// (no files) and `from .helpers import h` was a file called `.helpers` beside
// the importer. Every Python import reported no target.
func TestPythonImportTargetsFollowDottedModules(t *testing.T) {
	idx := pyTargetsFixture()
	var paths []string
	for _, cs := range idx {
		for _, c := range cs {
			paths = append(paths, c.FilePath)
		}
	}
	paths = append(paths, "shop/api/views.py", "shop/__init__.py")

	var got []int64
	reported := false
	r := New(idx, Options{
		Layout: NewLayout(paths, nil),
		OnImportTargets: func(fileID int64, targets []int64, wide bool) {
			if fileID == 1000 {
				reported, got = true, targets
			}
		},
	})
	file := "shop/api/views.py"
	fr := registry.FileRefs{
		FileID: 1000, Path: file, Language: "python",
		Imports: []registry.Import{
			{Path: "shop.models", Alias: ".Account", Line: 1}, // absolute: shop/models.py, not other/models.py
			{Path: "..billing", Alias: ".Invoice", Line: 2},   // two dots: shop/billing/__init__.py
			{Path: ".helpers", Alias: ".h", Line: 3},          // one dot: shop/api/helpers.py only
			{Path: "os", Line: 4},                             // the standard library: nothing
		},
		Symbols: within(90, file, "show"),
		Refs:    []registry.Reference{{ID: 1, Name: "h", Kind: "reference.call", Line: 15}},
	}
	resolveOne(t, r, fr)
	if !reported {
		t.Fatal("OnImportTargets was not called for the file")
	}
	if want := []int64{101, 103, 104}; !reflect.DeepEqual(got, want) {
		t.Errorf("import targets = %v, want %v", got, want)
	}
}

// TestPythonModuleOfReadsDottedNames is the mapper itself, which the qualified,
// named and renamed import rules all ask through moduleOf.
func TestPythonModuleOfReadsDottedNames(t *testing.T) {
	r := New(pyTargetsFixture(), Options{Layout: NewLayout([]string{
		"shop/models.py", "other/models.py", "shop/billing/__init__.py", "shop/api/helpers.py", "shop/models.go",
	}, nil)})
	spec := NewSpecs().For("python")
	at := func(p string) registry.SymbolIndexEntry { return registry.SymbolIndexEntry{FilePath: p} }

	abs := r.moduleOf(spec, "shop/api/views.py", "shop.models")
	if abs.where != presenceInRepo || abs.contains == nil {
		t.Fatalf("shop.models: where=%v contains=%v, want an in-repo module", abs.where, abs.contains != nil)
	}
	for p, want := range map[string]bool{"shop/models.py": true, "other/models.py": false, "shop/models.go": false} {
		if got := abs.contains(at(p)); got != want {
			t.Errorf("shop.models contains %s = %v, want %v", p, got, want)
		}
	}

	pkg := r.moduleOf(spec, "shop/api/views.py", "..billing")
	if !pkg.contains(at("shop/billing/__init__.py")) || pkg.contains(at("shop/api/billing.py")) {
		t.Error("..billing from shop/api is shop/billing/__init__.py and nothing beside the importer")
	}

	rel := r.moduleOf(spec, "shop/api/views.py", ".helpers")
	if !rel.contains(at("shop/api/helpers.py")) || rel.contains(at("elsewhere/helpers.py")) {
		t.Error(".helpers from shop/api is shop/api/helpers.py and no other helpers.py")
	}

	if ext := r.moduleOf(spec, "shop/api/views.py", "numpy.linalg"); ext.where != presenceExternal {
		t.Errorf("numpy.linalg: where = %v, want external", ext.where)
	}
}
