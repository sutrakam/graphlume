package cli

import (
	"os"
	"runtime/debug"
	"strings"
	"testing"
)

func TestLicenseIDsSplitsSPDXExpressions(t *testing.T) {
	cases := map[string]string{
		"MIT":                            "MIT",
		"BSD-3-Clause AND MPL-2.0":       "BSD-3-Clause MPL-2.0",
		"(Apache-2.0 OR MIT)":            "Apache-2.0 MIT",
		"Apache-2.0 WITH LLVM-exception": "Apache-2.0 LLVM-exception",
		"unknown":                        "unknown",
	}
	for in, want := range cases {
		if got := strings.Join(licenseIDs(in), " "); got != want {
			t.Errorf("licenseIDs(%q) = %q, want %q", in, got, want)
		}
	}
}

// The gate must fail on what it exists to catch: an injected module whose
// licence is unknown, and one under a licence nobody decided to accept.
func TestGateRejectsUnknownAndUnlistedLicences(t *testing.T) {
	mods := []moduleInfo{
		{Path: "example.com/ok", Version: "v1.0.0", License: "Apache-2.0"},
		{Path: "example.com/mpl", Version: "v1.0.0", License: "BSD-3-Clause AND MPL-2.0"},
		{Path: "example.com/mystery", Version: "v0.1.0", License: "unknown"},
		{Path: "example.com/empty", Version: "v0.1.0"},
		{Path: "example.com/gpl", Version: "v2.0.0", License: "GPL-3.0-only"},
		{Path: "example.com/ref", Version: "v0.0.1", License: "LicenseRef-unknown"},
	}
	problems := strings.Join(gateProblems(mods), "\n")
	for _, want := range []string{"example.com/mystery", "example.com/empty", "example.com/gpl v2.0.0: GPL-3.0-only", "LicenseRef-unknown"} {
		if !strings.Contains(problems, want) {
			t.Errorf("gate did not flag %q:\n%s", want, problems)
		}
	}
	for _, clean := range []string{"example.com/ok", "example.com/mpl"} {
		if strings.Contains(problems, clean+" ") {
			t.Errorf("gate flagged allowlisted %s:\n%s", clean, problems)
		}
	}
}

func TestSourceOfferNamesEveryMPLModule(t *testing.T) {
	mods := []moduleInfo{
		{Path: "github.com/cyphar/filepath-securejoin", Version: "v0.6.1", License: "BSD-3-Clause AND MPL-2.0"},
		{Path: "github.com/Example/Upper", Version: "v1.2.3", License: "MPL-2.0"},
		{Path: "example.com/mit", Version: "v1.0.0", License: "MIT"},
	}
	offers := strings.Join(mplSourceOffers(mods), "\n")
	if !strings.Contains(offers, "https://proxy.golang.org/github.com/cyphar/filepath-securejoin/@v/v0.6.1.zip") {
		t.Errorf("securejoin offer missing:\n%s", offers)
	}
	// The module proxy escapes capitals as "!" plus the lower-case letter.
	if !strings.Contains(offers, "https://proxy.golang.org/github.com/!example/!upper/@v/v1.2.3.zip") {
		t.Errorf("escaped path missing:\n%s", offers)
	}
	if strings.Contains(offers, "example.com/mit") {
		t.Errorf("an MIT module got a source offer:\n%s", offers)
	}
	doc := renderThirdParty(mods)
	if !strings.Contains(doc, "## Source offers (MPL-2.0)") {
		t.Errorf("rendered inventory has no source-offer section:\n%s", doc)
	}
}

// The test binary is a real Go binary with build info: the inventory built
// from its own deps passes, and one with a module removed names it.
func TestBinaryDriftNamesAModuleTheInventoryLacks(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok || len(bi.Deps) < 2 {
		t.Skip("no build info in the test binary")
	}
	var mods []moduleInfo
	for _, d := range bi.Deps {
		m := d
		if d.Replace != nil {
			m = d.Replace
		}
		mods = append(mods, moduleInfo{Path: d.Path, Version: m.Version})
	}
	drift, err := binaryDrift([]string{self}, mods)
	if err != nil {
		t.Fatal(err)
	}
	if len(drift) != 0 {
		t.Fatalf("drift against the binary's own deps: %v", drift)
	}
	missing := mods[0].Path
	drift, err = binaryDrift([]string{self}, mods[1:])
	if err != nil {
		t.Fatal(err)
	}
	if len(drift) != 1 || !strings.Contains(drift[0], missing) {
		t.Fatalf("drift = %v, want one line naming %s", drift, missing)
	}
}

func TestEveryNPMClosurePassesTheLicenceGate(t *testing.T) {
	mods := npmGateModules()
	seen := map[string]bool{}
	for _, m := range mods {
		seen[m.Path+"@"+m.Version] = true
	}
	for _, want := range []string{"npm:svelte2tsx@0.7.63", "npm:@sourcegraph/scip-python@0.6.8", "npm:axobject-query@4.1.0"} {
		if !seen[want] {
			t.Errorf("gate does not see %s", want)
		}
	}
	if p := gateProblems(mods); len(p) > 0 {
		t.Fatalf("licences outside the allowlist:\n%s", strings.Join(p, "\n"))
	}
}

// A module replaced by a directory in this tree (internal/thirdparty) is
// GraphLume's own source: a built binary records it as "(devel)", and it is
// neither third-party drift nor a row in the inventory.
func TestInTreeReplacementIsNotThirdParty(t *testing.T) {
	cases := []struct {
		d    *debug.Module
		want bool
	}{
		{&debug.Module{Path: "github.com/mattn/go-pointer", Version: "v0.0.1",
			Replace: &debug.Module{Path: "./internal/thirdparty/gopointer", Version: "(devel)"}}, true},
		{&debug.Module{Path: "example.com/a", Version: "v1.0.0"}, false},
		{&debug.Module{Path: "example.com/a", Version: "v1.0.0",
			Replace: &debug.Module{Path: "example.com/fork", Version: "v1.0.1"}}, false},
	}
	for _, c := range cases {
		if got := inTreeReplacement(c.d); got != c.want {
			t.Errorf("inTreeReplacement(%s => %v) = %v, want %v", c.d.Path, c.d.Replace, got, c.want)
		}
	}
	if !strings.Contains(linkedModulesFormat, "not .Replace.Version") {
		t.Errorf("linkedModulesFormat %q does not skip directory replacements", linkedModulesFormat)
	}
}
