package deadcode

import "testing"

// TestVendoredClassified: a definition in vendored third-party code is never
// reported as dead code, whichever conventional directory holds it.
func TestVendoredClassified(t *testing.T) {
	for _, p := range []string{
		"third_party/x/a.go",
		"external/lib/b.go",
		"extern/c/d.go",
		"web/bower_components/jq/e.go",
		"site/jspm_packages/f.go",
	} {
		if !isExpectedUncalled("function", "unusedHelper", p) {
			t.Errorf("%s: a vendored definition is reported as dead code", p)
		}
	}
	if isExpectedUncalled("function", "unusedHelper", "internal/pay/a.go") {
		t.Error("a first-party definition with no caller must still be reported")
	}
	if isExpectedUncalled("function", "unusedHelper", "pkg/external/client.go") {
		t.Error("a first-party package named external is not vendored code")
	}
}
