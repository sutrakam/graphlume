package docs

import (
	"strings"
	"testing"
)

// TestNamesAreNotMarkup: a file, a route or a table can be named with markup
// in it, and the document showed it as such: HTML ran where the renderer
// allows it, and an image was fetched when the document was opened.
func TestNamesAreNotMarkup(t *testing.T) {
	const evil = `<img src=x onerror=alert(1)>![p](http://x.test/p.png)`
	ev := Evidence{FilePath: evil + ".go", Line: 3, Source: "ast"}
	ref := SymbolRef{Name: evil, FQN: "pkg." + evil, Evidence: ev}
	v := &View{
		ComponentsDeclared: true, ConfigPath: ".graphlume.yml",
		Components:         []Component{{Name: evil, Include: []string{"a/`" + evil}}},
		Endpoints:          []EndpointFlow{{Endpoint: ref, Handler: &ref, Exposes: ev}},
		UnclaimedEndpoints: []Unclaimed{{Symbol: ref, Detail: evil}},
		Capabilities:       []Capability{{Component: evil, Include: []string{"a/`" + evil}, Endpoints: []SymbolRef{ref}}},
		Omissions:          []Omission{{Subject: "handlers for " + evil}},
	}
	for name, doc := range map[string]string{"architecture": v.ArchitectureMarkdown(), "capabilities": v.CapabilityMarkdown()} {
		if !strings.Contains(doc, "&lt;img src=x") {
			t.Errorf("%s: the name is not shown at all", name)
		}
		for i, line := range strings.Split(doc, "\n") {
			// A code span shows its content as it is.
			parts := strings.Split(line, "`")
			for j := 0; j < len(parts); j += 2 {
				if strings.Contains(parts[j], "<img") || strings.Contains(parts[j], "![p]") && !strings.Contains(parts[j], `["`) && !strings.Contains(parts[j], `[["`) && !strings.Contains(parts[j], `(["`) {
					t.Errorf("%s line %d holds markup from a name: %s", name, i+1, line)
				}
			}
		}
	}
}

// Ordinary names keep their text.
func TestPlainNamesAreUnchanged(t *testing.T) {
	for _, s := range []string{"GET /users/{id}", "shop.Order_Save", "a -> b", "src/a-b.ts:12 (ast, high)"} {
		if got := cell(s); got != s {
			t.Errorf("cell(%q) = %q", s, got)
		}
	}
	if got := cell("Map<K|V>"); got != `Map&lt;K\|V>` {
		t.Errorf("cell of a generic type = %q", got)
	}
}
