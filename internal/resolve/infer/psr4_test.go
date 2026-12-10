package infer

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// TestPSR4Resolution: a PHP namespace reaches the file Composer's psr-4 map
// says, not the one whose directory happens to be spelled alike, and only
// inside the project that declares the map.
func TestPSR4Resolution(t *testing.T) {
	files := []string{
		"composer.json", "src/Util/Helper.php", "app/Util/Helper.php",
		"tests/Unit/HelperTest.php", "services/billing/composer.json", "services/billing/lib/Util/Helper.php",
	}
	layout := NewLayout(files, nil)
	layout.SetPSR4([]PSR4Mapping{
		{Namespace: "App", Dirs: []string{"src"}},
		{Namespace: "Tests", Dirs: []string{"tests"}},
		{Project: "services/billing", Namespace: "Billing", Dirs: []string{"services/billing/lib"}},
	})
	r := New(nil, Options{Layout: layout})
	spec := r.specs.For("php")

	imp := func(from, path string) importSet {
		s := buildImportSet(spec, []registry.Import{{Path: path}})
		s.from = from
		return s
	}
	m, ok := r.classImport(imp("src/Main.php", "App.Util.Helper"), "Helper")
	if !ok || m.where != presenceInRepo || !named(m, "src/Util/Helper.php") {
		t.Fatalf("App\\Util\\Helper is not src/Util/Helper.php: %+v", m)
	}
	if named(m, "app/Util/Helper.php") || named(m, "services/billing/lib/Util/Helper.php") {
		t.Error("a same-named file elsewhere was taken for the mapped one")
	}
	if m, _ := r.classImport(imp("tests/Unit/HelperTest.php", "Tests.Unit.HelperTest"), "HelperTest"); !named(m, "tests/Unit/HelperTest.php") {
		t.Error("the Tests\\ prefix did not resolve")
	}
	// The billing map does not apply to files outside that project.
	if got := layout.PSR4Targets("src/Main.php", "Billing.Util.Helper"); got != nil {
		t.Errorf("a project's map leaked: %v", got)
	}
	if got := layout.PSR4Targets("services/billing/x.php", "Billing.Util.Helper"); len(got) != 1 || got[0] != "services/billing/lib/util/helper" {
		t.Errorf("billing map = %v", got)
	}

	among := []registry.SymbolIndexEntry{entry(1, "Helper", "app/Util/Helper.php"), entry(2, "Helper", "src/Util/Helper.php")}
	c := call{spec: spec, imports: imp("src/Main.php", "App.Util.Helper")}
	got := r.importedByName(c, "Helper", among)
	if len(got) != 1 || got[0].FilePath != "src/Util/Helper.php" {
		t.Errorf("importedByName = %v", got)
	}
}
