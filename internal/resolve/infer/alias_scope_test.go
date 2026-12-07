package infer

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// TestPathAliasStaysInTheImportingProject: `@/lib/api` written in one app of
// a monorepo is that app's src/lib/api, not another app's file of the same
// tail. Each app's alias is defined by its own manifest.
func TestPathAliasStaysInTheImportingProject(t *testing.T) {
	files := []string{
		"apps/web/package.json", "apps/web/src/lib/api.ts", "apps/web/src/main.ts",
		"apps/admin/package.json", "apps/admin/src/lib/api.ts",
	}
	r := New(nil, Options{Layout: NewLayout(files, nil)})
	for _, spec := range []string{"@/lib/api", "~/lib/api", "#/lib/api", "src/lib/api"} {
		m := r.scriptModule("apps/web/src/main.ts", spec)
		if m.contains == nil {
			t.Fatalf("%s: no module", spec)
		}
		if !m.contains(registry.SymbolIndexEntry{FilePath: "apps/web/src/lib/api.ts"}) {
			t.Errorf("%s: the importing app's own file is not the module", spec)
		}
		if m.contains(registry.SymbolIndexEntry{FilePath: "apps/admin/src/lib/api.ts"}) {
			t.Errorf("%s: another app's file was taken for the module", spec)
		}
	}
	// Outside any project nothing narrows: the alias is the repository's.
	flat := New(nil, Options{Layout: NewLayout([]string{"src/lib/api.ts", "src/main.ts"}, nil)})
	if m := flat.scriptModule("src/main.ts", "@/lib/api"); m.contains == nil ||
		!m.contains(registry.SymbolIndexEntry{FilePath: "src/lib/api.ts"}) {
		t.Error("a single-project repository lost its alias")
	}
}

// TestSvelteKitLibAliasInScriptModules: `$lib` is SvelteKit's for every file
// of the app, .ts and .js modules as well as components. A specifier that
// begins with `$` is never a package name, so it is never external.
func TestSvelteKitLibAliasInScriptModules(t *testing.T) {
	files := []string{"web/package.json", "web/src/lib/format.ts", "web/src/routes/+page.ts", "web/src/hooks.server.js"}
	r := New(nil, Options{Layout: NewLayout(files, nil)})
	for _, from := range []string{"web/src/routes/+page.ts", "web/src/hooks.server.js"} {
		m := r.scriptModule(from, "$lib/format")
		if m.where == presenceExternal {
			t.Errorf("%s: $lib was taken for an external package", from)
		}
		if m.contains == nil || !m.contains(registry.SymbolIndexEntry{FilePath: "web/src/lib/format.ts"}) {
			t.Errorf("%s: $lib/format is not web/src/lib/format.ts", from)
		}
	}
}
