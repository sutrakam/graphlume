package indexer

import (
	"slices"
	"strings"
	"testing"
)

func TestNPMManifestClosureDigestFollowsEveryPackage(t *testing.T) {
	m, ok := NPMManifestFor(Svelte2TSX)
	if !ok || len(m.Deps) < 2 {
		t.Fatal("svelte2tsx has no closure")
	}
	base := m.ClosureDigest()
	if len(base) != 64 {
		t.Fatalf("ClosureDigest = %q, want hex SHA-256", base)
	}
	withDeps := func(f func([]NPMPackage)) NPMManifest {
		c := m
		c.Deps = slices.Clone(m.Deps)
		f(c.Deps)
		return c
	}
	reordered := withDeps(func(d []NPMPackage) { d[0], d[1] = d[1], d[0] })
	if reordered.ClosureDigest() != base {
		t.Error("the digest depends on the order the closure is listed in")
	}
	for name, c := range map[string]NPMManifest{
		"a dep's integrity": withDeps(func(d []NPMPackage) { d[len(d)-1].Integrity = "sha512-other" }),
		"a dep's version":   withDeps(func(d []NPMPackage) { d[0].Version = "9.9.9" }),
		"a dropped dep":     {Top: m.Top, Deps: m.Deps[1:], Entry: m.Entry, Peers: m.Peers},
	} {
		if c.ClosureDigest() == base {
			t.Errorf("changing %s left the digest unchanged", name)
		}
	}
	top := m
	top.Top.Integrity = "sha512-other"
	if top.ClosureDigest() == base {
		t.Error("changing the top package's integrity left the digest unchanged")
	}
}

func TestNPMManifestCoversNativePins(t *testing.T) {
	for _, ix := range []Indexer{SCIPTypeScript, SCIPPython, Svelte2TSX} {
		var pin Pin
		for _, p := range Pins() {
			if p.Indexer == ix {
				pin = p
			}
		}
		m, ok := NPMManifestFor(ix)
		if !ok {
			t.Fatalf("%s: no manifest", ix)
		}
		if m.Top.Name != pin.NPMPackage || m.Top.Version != pin.Version {
			t.Fatalf("%s: manifest top %s@%s, pin %s@%s", ix, m.Top.Name, m.Top.Version, pin.NPMPackage, pin.Version)
		}
		for _, pk := range append([]NPMPackage{m.Top}, m.Deps...) {
			if !strings.HasPrefix(pk.Integrity, "sha512-") || len(pk.Integrity) != len("sha512-")+88 {
				t.Errorf("%s: %s integrity %q is not a sha512 SRI", ix, pk.Name, pk.Integrity)
			}
			if !strings.HasPrefix(pk.URL(), "https://registry.npmjs.org/") || !strings.HasSuffix(pk.URL(), "-"+pk.Version+".tgz") {
				t.Errorf("%s: %s url %q", ix, pk.Name, pk.URL())
			}
			if pk.License == "" {
				t.Errorf("%s: %s has no licence recorded", ix, pk.Name)
			}
		}
	}
}

func TestNPMManifestTypeScriptClosureIsExact(t *testing.T) {
	m, _ := NPMManifestFor(SCIPTypeScript)
	want := map[string]string{"commander": "12.1.0", "google-protobuf": "3.21.4", "progress": "2.0.3", "typescript": "5.9.3"}
	if len(m.Deps) != len(want) {
		t.Fatalf("deps = %+v", m.Deps)
	}
	for _, d := range m.Deps {
		if want[d.Name] != d.Version {
			t.Errorf("%s@%s not in the pinned closure", d.Name, d.Version)
		}
	}
	if m.Entry != "dist/src/main.js" {
		t.Fatalf("entry = %q", m.Entry)
	}
}

func TestNPMPackageURLDropsScopeFromBasename(t *testing.T) {
	p := NPMPackage{Name: "@sourcegraph/scip-typescript", Version: "0.3.14"}
	if got := p.URL(); got != "https://registry.npmjs.org/@sourcegraph/scip-typescript/-/scip-typescript-0.3.14.tgz" {
		t.Fatalf("URL = %q", got)
	}
}

func TestNPMManifestSvelteClosureIsExact(t *testing.T) {
	m, ok := NPMManifestFor(Svelte2TSX)
	if !ok {
		t.Fatal("no svelte2tsx closure")
	}
	if m.Top.Name != "svelte2tsx" || m.Top.Version != "0.7.63" || m.Entry != "" {
		t.Fatalf("top = %+v, entry %q", m.Top, m.Entry)
	}
	if len(m.Deps) != 22 {
		t.Fatalf("%d deps, want 22", len(m.Deps))
	}
	dirs := map[string]bool{}
	got := map[string]string{}
	for _, d := range m.Deps {
		if dirs[d.Dir()] {
			t.Errorf("two packages at %s", d.Dir())
		}
		dirs[d.Dir()] = true
		got[d.Name] = d.Version
	}
	for name, v := range map[string]string{"svelte": "5.57.3", "typescript": "5.9.3", "@types/estree": "1.0.10", "acorn": "8.19.0", "magic-string": "0.30.21"} {
		if got[name] != v {
			t.Errorf("%s@%s, want %s", name, got[name], v)
		}
	}
	if strings.Join(m.Peers, ",") != "svelte,typescript" {
		t.Errorf("peers = %v", m.Peers)
	}
}
