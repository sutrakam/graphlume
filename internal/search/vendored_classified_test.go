package search

import "testing"

// TestVendoredClassified: third-party code kept in any of the conventional
// directories is classified vendored, so fusion ranks it lower. The directory
// names are matched as whole path segments.
func TestVendoredClassified(t *testing.T) {
	for _, p := range []string{
		"third_party/x/a.c",
		"external/lib/b.go",
		"extern/c/d.h",
		"web/bower_components/jq/e.js",
		"site/jspm_packages/npm/f.js",
	} {
		if !VendoredPath(p) {
			t.Errorf("%s is not classified vendored", p)
		}
		if !PathStructure(p).Vendored || StructuralMultiplier(PathStructure(p)) != 500 {
			t.Errorf("%s is not ranked lower", p)
		}
	}
	// external/ and extern/ name third-party code only at the repository
	// root: deeper down they are ordinary first-party package names.
	for _, p := range []string{"externals/a.go", "pkg/external_api.go", "pkg/extern_util.go", "bower.json",
		"pkg/external/client.go", "src/extern/glue.c"} {
		if VendoredPath(p) {
			t.Errorf("%s is classified vendored", p)
		}
	}
}
