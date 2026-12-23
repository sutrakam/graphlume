package infer

import (
	"os"
	"regexp"
	"testing"
)

func TestEveryRuleConstantHasAReason(t *testing.T) {
	src, err := os.ReadFile("shaped.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^\s*(rule[A-Z]\w*)\s*=\s*"([^"]+)"`)
	found := re.FindAllStringSubmatch(string(src), -1)
	if len(found) < 20 {
		t.Fatalf("found %d rule constants; the pattern no longer matches shaped.go", len(found))
	}
	for _, m := range found {
		if got := ClassifyReason(m[2]); got == ReasonUnknown {
			t.Errorf("%s (%q) classifies as unknown", m[1], m[2])
		}
	}
}

func TestClassifyReasonIgnoresSuffixes(t *testing.T) {
	cases := map[string]ResolutionReason{
		ruleOnlyMember: ReasonOnlyMember,
		ruleOnlyMember + "; this index does not record what the call was made on, re-index to bind it properly": ReasonOnlyMember,
		"unique name in repository, no import evidence":                                                         ReasonUniqueName,
		ruleSameFile + " (2 of 3)": ReasonSameFile,
		"something no rule says":   ReasonUnknown,
	}
	for text, want := range cases {
		if got := ClassifyReason(text); got != want {
			t.Errorf("ClassifyReason(%q) = %s, want %s", text, got, want)
		}
	}
}

// TestUniquenessIsUnchanged: the consumer moved from prefixes to the enum;
// the set of reasons it refuses on a retry is exactly what it was.
func TestUniquenessIsUnchanged(t *testing.T) {
	for _, text := range []string{"unique name in repository, no import evidence", ruleOnlyMember, ruleOnlyType, ruleOnlyFree, ruleExtension} {
		if !claimsRepositoryUniqueness(text) {
			t.Errorf("%q no longer claims repository uniqueness", text)
		}
	}
	for _, text := range []string{ruleSameFile, ruleImportedByName, "unique name in service subproject", "the only macro of this name in the repository"} {
		if claimsRepositoryUniqueness(text) {
			t.Errorf("%q now claims repository uniqueness", text)
		}
	}
}

func TestReasonKeyDropsQualifiers(t *testing.T) {
	a := ReasonKey("declared on the receiver's stated type (Foo)")
	b := ReasonKey("declared on the receiver's stated type (Bar)")
	if a != b || a == "unknown" {
		t.Fatalf("keys %q and %q must be one known rule", a, b)
	}
	if ReasonKey("no such rule at all") != "unknown" {
		t.Fatal("unmatched text must be unknown")
	}
}
