package main

import (
	"strings"
	"testing"
	"time"
)

var old = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
var cutoff = time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)

type fakeReg map[string]map[string]Release

func (f fakeReg) Releases(name string) (map[string]Release, error) { return f[name], nil }

func rel(v string, deps map[string]string) Release {
	return Release{Version: v, License: "MIT", Integrity: "sha512-" + v, Dependencies: deps, Published: old}
}

func TestSatisfies(t *testing.T) {
	for _, c := range []struct {
		v, r string
		want bool
	}{
		{"1.3.0", "^1.3.0", true}, {"2.0.0", "^1.3.0", false},
		{"0.30.21", "^0.30.11", true}, {"0.31.0", "^0.30.11", false}, {"0.0.4", "^0.0.3", false},
		{"1.2.9", "~1.2.3", true}, {"1.3.0", "~1.2.3", false},
		{"5.3.1", "5.3.1", true}, {"5.3.2", "5.3.1", false},
		{"4.9.5", "^4.9.4 || ^5.0.0", true},
		{"5.9.3", "^3.55 || ^4.0.0-next.0 || ^4.0 || ^5.0.0-next.0", true},
		{"2.1.0", ">=1.2.0 <2.0.0", false}, {"1.5.0", "1.x", true}, {"3.0.0", "*", true},
		{"1.5.0", "1.0.0 - 1.9.9", true}, {"2.0.0", "1.0.0 - 1.9.9", false},
	} {
		if got := satisfies(c.v, c.r); got != c.want {
			t.Errorf("satisfies(%q, %q) = %v, want %v", c.v, c.r, got, c.want)
		}
	}
}

func TestResolveWalksTransitiveDependencies(t *testing.T) {
	reg := fakeReg{
		"a": {"1.0.0": rel("1.0.0", map[string]string{"b": "^1.0.0"})},
		"b": {"1.2.0": rel("1.2.0", map[string]string{"c": "~2.0.0"})},
		"c": {"2.0.1": rel("2.0.1", nil), "2.0.5": rel("2.0.5", nil), "2.1.0": rel("2.1.0", nil)},
	}
	cl, err := Resolve(reg, "a", "1.0.0", nil, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, d := range cl.Deps {
		got = append(got, d.Name+"@"+d.Version+":"+d.InstallDir)
	}
	if strings.Join(got, ",") != "b@1.2.0:,c@2.0.5:" {
		t.Fatalf("deps = %v", got)
	}
}

func TestResolveNestsAConflictingVersion(t *testing.T) {
	reg := fakeReg{
		"a": {"1.0.0": rel("1.0.0", map[string]string{"b": "^1", "c": "^1"})},
		"b": {"1.0.0": rel("1.0.0", map[string]string{"c": "^2"})},
		"c": {"1.4.0": rel("1.4.0", nil), "2.1.0": rel("2.1.0", nil)},
	}
	cl, err := Resolve(reg, "a", "1.0.0", nil, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"c@1.4.0": "", "c@2.1.0": "node_modules/b/node_modules/c", "b@1.0.0": ""}
	if len(cl.Deps) != len(want) {
		t.Fatalf("deps = %+v", cl.Deps)
	}
	for _, d := range cl.Deps {
		if dir, ok := want[d.Name+"@"+d.Version]; !ok || dir != d.InstallDir {
			t.Errorf("%s@%s at %q", d.Name, d.Version, d.InstallDir)
		}
	}
}

func TestResolveRefusesAnInstallScript(t *testing.T) {
	for script, wantErr := range map[string]string{"postinstall": "b@1.0.0 has a postinstall script", "gyp": "b@1.0.0 builds a native addon"} {
		b := rel("1.0.0", nil)
		if script == "gyp" {
			b.GypFile = true
		} else {
			b.Scripts = map[string]string{script: "node x.js"}
		}
		reg := fakeReg{"a": {"1.0.0": rel("1.0.0", map[string]string{"b": "1.0.0"})}, "b": {"1.0.0": b}}
		if _, err := Resolve(reg, "a", "1.0.0", nil, cutoff); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("%s: err = %v", script, err)
		}
	}
	b := rel("1.0.0", nil)
	b.Scripts = map[string]string{"prepare": "npm run build"}
	reg := fakeReg{"a": {"1.0.0": rel("1.0.0", map[string]string{"b": "1.0.0"})}, "b": {"1.0.0": b}}
	if _, err := Resolve(reg, "a", "1.0.0", nil, cutoff); err != nil {
		t.Fatalf("prepare refused: %v", err)
	}
}

func TestResolveSkipsReleasesNewerThanTheCutoff(t *testing.T) {
	fresh := rel("1.1.0", nil)
	fresh.Published = cutoff.Add(24 * time.Hour)
	reg := fakeReg{"a": {"1.0.0": rel("1.0.0", map[string]string{"b": "^1.0.0"})}, "b": {"1.0.0": rel("1.0.0", nil), "1.1.0": fresh}}
	cl, err := Resolve(reg, "a", "1.0.0", nil, cutoff)
	if err != nil || len(cl.Deps) != 1 || cl.Deps[0].Version != "1.0.0" {
		t.Fatalf("deps = %+v, %v", cl.Deps, err)
	}
}

func TestResolveKeepsExactPinsAndNamesPeers(t *testing.T) {
	a := rel("1.0.0", nil)
	a.PeerDependencies = map[string]string{"p": "^1.0.0"}
	reg := fakeReg{"a": {"1.0.0": a}, "p": {"1.2.0": rel("1.2.0", nil), "1.9.0": rel("1.9.0", nil)}}
	cl, err := Resolve(reg, "a", "1.0.0", map[string]string{"p": "1.2.0"}, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if len(cl.Deps) != 1 || cl.Deps[0].Version != "1.2.0" || strings.Join(cl.Peers, ",") != "p" {
		t.Fatalf("closure = %+v", cl)
	}
}

func TestResolveRefusesAPinOutsideARange(t *testing.T) {
	reg := fakeReg{"a": {"1.0.0": rel("1.0.0", map[string]string{"b": "^1.0.0"})}, "b": {"2.0.0": rel("2.0.0", nil)}}
	if _, err := Resolve(reg, "a", "1.0.0", map[string]string{"b": "2.0.0"}, cutoff); err == nil || !strings.Contains(err.Error(), "b@2.0.0 is pinned but a wants ^1.0.0") {
		t.Fatalf("err = %v", err)
	}
}

// M2: npm installs optional dependencies; a closure without them is not the
// tree npm would build. One that names an os or cpu is platform-specific and
// optional, so it is left out; a required package that names one is refused.
func TestResolveOptionalDependenciesAndPlatforms(t *testing.T) {
	a := rel("1.0.0", map[string]string{"b": "^1.0.0"})
	a.OptionalDependencies = map[string]string{"o": "^1.0.0", "fsevents": "^2.0.0"}
	fse := rel("2.3.3", nil)
	fse.OS = []string{"darwin"}
	reg := fakeReg{
		"a": {"1.0.0": a}, "b": {"1.0.0": rel("1.0.0", nil)},
		"o": {"1.1.0": rel("1.1.0", nil)}, "fsevents": {"2.3.3": fse},
	}
	cl, err := Resolve(reg, "a", "1.0.0", nil, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range cl.Deps {
		got = append(got, d.Name)
	}
	if strings.Join(got, ",") != "b,o" {
		t.Fatalf("deps = %v, want b and the optional o, without fsevents", got)
	}

	b := rel("1.0.0", nil)
	b.CPU = []string{"x64"}
	reg = fakeReg{"a": {"1.0.0": rel("1.0.0", map[string]string{"b": "1.0.0"})}, "b": {"1.0.0": b}}
	if _, err := Resolve(reg, "a", "1.0.0", nil, cutoff); err == nil || !strings.Contains(err.Error(), "b@1.0.0") {
		t.Fatalf("err = %v, want a platform-specific required package refused", err)
	}
}
