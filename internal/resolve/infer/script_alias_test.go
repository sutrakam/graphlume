package infer

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

func scriptLayout(files []string, aliases []ScriptAlias) *Layout {
	l := NewLayout(files, nil)
	l.SetScriptAliases(aliases)
	return l
}

func named(m module, p string) bool {
	return m.contains != nil && m.contains(registry.SymbolIndexEntry{FilePath: p})
}

// TestTSPathsAliasResolved: a tsconfig `paths` alias a project defines names
// the file its target says, whatever the alias is spelled, and only inside the
// project that defines it.
func TestTSPathsAliasResolved(t *testing.T) {
	files := []string{
		"apps/web/package.json", "apps/web/tsconfig.json", "apps/web/src/main.ts", "apps/web/src/lib/api.ts",
		"apps/web/src/shared/format.ts", "apps/admin/package.json", "apps/admin/src/lib/api.ts", "apps/admin/src/main.ts",
	}
	r := New(nil, Options{Layout: scriptLayout(files, []ScriptAlias{
		{Project: "apps/web", Pattern: "@app/*", Targets: []string{"apps/web/src/*"}},
		{Project: "apps/web", Pattern: "@shared/*", Targets: []string{"apps/web/src/shared/*"}},
		{Project: "apps/web", Pattern: "@api", Targets: []string{"apps/web/src/lib/api.ts"}},
	})})
	m := r.scriptModule("apps/web/src/main.ts", "@app/lib/api")
	if m.where == presenceExternal || !named(m, "apps/web/src/lib/api.ts") {
		t.Fatalf("@app/lib/api is not apps/web/src/lib/api.ts: %+v", m)
	}
	if named(m, "apps/admin/src/lib/api.ts") {
		t.Error("another project's file was taken for the alias target")
	}
	if m := r.scriptModule("apps/web/src/main.ts", "@shared/format"); !named(m, "apps/web/src/shared/format.ts") {
		t.Error("the longer-prefix alias @shared/* did not resolve")
	}
	if m := r.scriptModule("apps/web/src/main.ts", "@api"); !named(m, "apps/web/src/lib/api.ts") {
		t.Error("an exact alias did not resolve")
	}
	// The alias belongs to apps/web: apps/admin does not define it.
	if got := r.layout.ScriptAliasTargets("apps/admin/src/main.ts", "@app/lib/api"); got != nil {
		t.Errorf("an alias leaked into a project that does not define it: %v", got)
	}
}

// TestWorkspacePackageNameResolved: a workspace package's name is its
// directory, from every project beneath the workspace root, with or without a
// sub-path.
func TestWorkspacePackageNameResolved(t *testing.T) {
	files := []string{
		"package.json", "apps/web/src/main.ts", "packages/ui/package.json", "packages/ui/src/index.ts",
		"packages/ui/src/button.tsx", "packages/other/src/button.tsx",
	}
	r := New(nil, Options{Layout: scriptLayout(files, []ScriptAlias{
		{Pattern: "@acme/ui", Targets: []string{"packages/ui/src/index.ts"}},
		{Pattern: "@acme/ui/*", Targets: []string{"packages/ui/*", "packages/ui/src/*"}},
	})})
	m := r.scriptModule("apps/web/src/main.ts", "@acme/ui")
	if m.where == presenceExternal || !named(m, "packages/ui/src/index.ts") {
		t.Fatalf("@acme/ui is not packages/ui/src/index.ts: %+v", m)
	}
	if named(m, "packages/ui/src/button.tsx") {
		t.Error("the package entry matched a sibling file")
	}
	m = r.scriptModule("apps/web/src/main.ts", "@acme/ui/button")
	if !named(m, "packages/ui/src/button.tsx") || named(m, "packages/other/src/button.tsx") {
		t.Errorf("@acme/ui/button resolved to the wrong file: %+v", m)
	}
}
