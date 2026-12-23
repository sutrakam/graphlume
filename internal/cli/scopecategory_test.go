package cli

import "testing"

// C# is indexed as c_sharp: a C# library (Humanizer) was reported as
// "Config & Infra" because only "csharp" was listed as code.
func TestScopeCategoryCountsSourceLanguagesAsCode(t *testing.T) {
	for _, l := range []string{"c_sharp", "csharp", "go", "tsx", "objc", "fsharp", "groovy", "kotlin"} {
		if got := scopeCategory(l); got != "Code" {
			t.Errorf("%s: %q, want Code", l, got)
		}
	}
	for l, want := range map[string]string{
		"yaml": "Config & Infra", "dockerfile": "Config & Infra", "vue": "UI / Templates",
		"sql": "DB & Migrations", "markdown": "Docs & Text", "": "Other / Binary",
	} {
		if got := scopeCategory(l); got != want {
			t.Errorf("%s: %q, want %q", l, got, want)
		}
	}
}
