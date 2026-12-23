package workspace

import "testing"

func byName(r Report, name string) *Affected {
	for i := range r.Affected {
		if r.Affected[i].Name == name {
			return &r.Affected[i]
		}
	}
	return nil
}

func TestAffectedGoModules(t *testing.T) {
	ms := Discover(map[string][]byte{
		"core/go.mod": []byte("module example.test/core\n\ngo 1.22\n"),
		"mid/go.mod":  []byte("module example.test/mid\n\nrequire (\n\texample.test/core v0.0.0\n)\n\nreplace example.test/core => ../core\n"),
		"app/go.mod":  []byte("module example.test/app\n\nrequire example.test/mid v0.0.0 // indirect\n"),
		"solo/go.mod": []byte("module example.test/solo\n\nrequire github.com/x/y v1.0.0\n"),
	})
	r := Affect(ms, Change{Files: []string{"core/a.go"}, Symbols: map[string][]string{"core/a.go": {"Parse"}}})
	core, mid, app := byName(r, "example.test/core"), byName(r, "example.test/mid"), byName(r, "example.test/app")
	if core == nil || core.Tier != TierExact || len(core.Symbols) != 1 || core.Symbols[0] != "Parse" {
		t.Fatalf("core = %+v", core)
	}
	if mid == nil || mid.Via != "example.test/core" || mid.Tier != TierHigh {
		t.Fatalf("mid = %+v", mid)
	}
	if app == nil || app.Via != "example.test/mid" {
		t.Fatalf("app = %+v", app)
	}
	if byName(r, "example.test/solo") != nil {
		t.Fatalf("solo must not be affected: %+v", r.Affected)
	}
}

func TestAffectedPnpmWorkspace(t *testing.T) {
	ms := Discover(map[string][]byte{
		"pnpm-workspace.yaml":        []byte("packages:\n  - packages/*\n"),
		"package.json":               []byte(`{"name":"root","private":true}`),
		"packages/ui/package.json":   []byte(`{"name":"@acme/ui","dependencies":{"react":"18"}}`),
		"packages/web/package.json":  []byte(`{"name":"@acme/web","dependencies":{"@acme/ui":"workspace:*"}}`),
		"packages/docs/package.json": []byte(`{"name":"@acme/docs","devDependencies":{"left-pad":"1"}}`),
	})
	for _, m := range ms {
		if m.Kind != "pnpm" {
			t.Fatalf("kind = %s", m.Kind)
		}
	}
	r := Affect(ms, Change{Files: []string{"packages/ui/src/button.ts", "README.md"}})
	if a := byName(r, "@acme/web"); a == nil || a.Via != "@acme/ui" {
		t.Fatalf("web = %+v", a)
	}
	if byName(r, "@acme/docs") != nil {
		t.Fatalf("docs must not be affected")
	}
}

func TestAffectedUnknownEdgeFailsSafe(t *testing.T) {
	ms := Discover(map[string][]byte{
		"libs/a/Cargo.toml": []byte("[package]\nname = \"a\"\n"),
		"libs/b/Cargo.toml": []byte("[package]\nname = \"b\"\n\n[dependencies]\nvendored = { path = \"../../outside/vendored\" }\n"),
		"libs/c/Cargo.toml": []byte("[package]\nname = \"c\"\n\n[dependencies]\nserde = \"1\"\n"),
	})
	r := Affect(ms, Change{Files: []string{"libs/a/src/lib.rs"}})
	b := byName(r, "b")
	if b == nil || b.Tier != TierLow {
		t.Fatalf("b must be affected at the low tier: %+v", r.Affected)
	}
	if byName(r, "c") != nil {
		t.Fatalf("c has only resolved edges and must stay unaffected")
	}
	if len(Affect(ms, Change{}).Affected) != 0 {
		t.Fatalf("no change, nothing affected")
	}
}

func TestDiscoverMavenAndGradle(t *testing.T) {
	ms := Discover(map[string][]byte{
		"m/core/pom.xml":     []byte("<project><parent><artifactId>p</artifactId></parent><artifactId>core</artifactId></project>"),
		"m/web/pom.xml":      []byte("<project><artifactId>web</artifactId><dependencies><dependency><artifactId>core</artifactId></dependency></dependencies></project>"),
		"g/lib/build.gradle": []byte("plugins {}"),
		"g/app/build.gradle": []byte("dependencies { implementation project(':g:lib') }"),
	})
	r := Affect(ms, Change{Files: []string{"m/core/X.java", "g/lib/Y.java"}})
	if byName(r, "web") == nil || byName(r, ":g:app") == nil {
		t.Fatalf("dependents missing: %+v", r.Affected)
	}
}
