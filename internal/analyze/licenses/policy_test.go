package licenses

import (
	"strings"
	"testing"
)

func TestLicenseGateDenies(t *testing.T) {
	p, err := ParsePolicy([]byte(`
allow: [MIT, Apache-2.0, BSD-3-Clause]
deny: [GPL-3.0-only, AGPL-3.0-only]
review: [MPL-2.0]
exceptions:
  - package: example.com/special
    reason: vendored under a separate agreement
`))
	if err != nil {
		t.Fatal(err)
	}
	deps := []Dependency{
		{Name: "a/mit", Ecosystem: "go"},
		{Name: "a/gpl", Ecosystem: "go"},
		{Name: "a/mpl", Ecosystem: "go"},
		{Name: "a/unknown", Ecosystem: "go"},
		{Name: "a/odd", Ecosystem: "go"},
		{Name: "a/choice", Ecosystem: "go"},
		{Name: "example.com/special", Ecosystem: "go"},
	}
	found := []Result{
		{License: "MIT"},
		{License: "GPL-3.0-only"},
		{License: "MPL-2.0"},
		{License: "unknown", Reason: "no licence file in the module cache"},
		{License: "ISC"},
		{License: "GPL-3.0-only OR MIT"},
		{License: "GPL-3.0-only"},
	}
	got := p.Evaluate(deps, found)
	want := map[string]Verdict{
		"a/mit": VerdictAllowed, "a/gpl": VerdictDenied, "a/mpl": VerdictReview,
		"a/unknown": VerdictReview, "a/odd": VerdictDenied, "a/choice": VerdictAllowed,
		"example.com/special": VerdictExcepted,
	}
	for _, f := range got {
		if f.Verdict != want[f.Name] {
			t.Errorf("%s: verdict %s, want %s (%s)", f.Name, f.Verdict, want[f.Name], f.Reason)
		}
	}
	if !HasFailures(got) {
		t.Error("a denied dependency must fail the gate")
	}
	for _, f := range got {
		if f.Name == "a/odd" && !strings.Contains(f.Reason, "allow") {
			t.Errorf("an id outside the allow list should say so: %q", f.Reason)
		}
	}
}

func TestLicensePolicyRejectsUnknownKeysAndBareExceptions(t *testing.T) {
	if _, err := ParsePolicy([]byte("alow: [MIT]\n")); err == nil {
		t.Error("a misspelt key must be an error, not a silently empty policy")
	}
	if _, err := ParsePolicy([]byte("exceptions:\n  - package: x\n")); err == nil {
		t.Error("an exception needs a reason")
	}
	if _, err := ParsePolicy([]byte("allow: [NOT-A-LICENCE-ID!]\n")); err == nil {
		t.Error("an unrecognisable id must be an error")
	}
}

// An exception names a package in one ecosystem: an npm foo must not excuse a
// PyPI foo with a denied licence. Without an ecosystem it covers the name
// only while one ecosystem has it.
func TestLicenseExceptionIsScopedToItsEcosystem(t *testing.T) {
	p, err := ParsePolicy([]byte(`
deny: [GPL-3.0-only]
exceptions:
  - package: foo
    ecosystem: npm
    reason: owner confirmed the terms
  - package: bar
    reason: owner confirmed the terms
`))
	if err != nil {
		t.Fatal(err)
	}
	deps := []Dependency{
		{Name: "foo", Ecosystem: "npm"},
		{Name: "foo", Ecosystem: "pypi"},
		{Name: "bar", Ecosystem: "npm"},
		{Name: "bar", Ecosystem: "cargo"},
	}
	found := []Result{{License: "GPL-3.0-only"}, {License: "GPL-3.0-only"}, {License: "GPL-3.0-only"}, {License: "GPL-3.0-only"}}
	got := p.Evaluate(deps, found)
	want := []Verdict{VerdictExcepted, VerdictDenied, VerdictDenied, VerdictDenied}
	for i, f := range got {
		if f.Verdict != want[i] {
			t.Errorf("%s (%s): verdict %s, want %s (%s)", f.Name, f.Ecosystem, f.Verdict, want[i], f.Reason)
		}
	}
	if !strings.Contains(got[2].Reason, "ecosystem") {
		t.Errorf("an unscoped exception skipped for a shared name should say to add an ecosystem: %q", got[2].Reason)
	}

	// The same unscoped exception applies when only one ecosystem has bar.
	got = p.Evaluate(deps[2:3], found[2:3])
	if got[0].Verdict != VerdictExcepted {
		t.Errorf("unscoped exception, one ecosystem: %+v", got[0])
	}
}
