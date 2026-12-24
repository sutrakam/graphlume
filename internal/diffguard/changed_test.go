package diffguard

import (
	"context"
	"strings"
	"testing"
)

func TestChangedFunctions(t *testing.T) {
	e := NewEngine()
	const base = "package p\n\nfunc A() int { return 1 }\n\nfunc B() int { return 2 }\n\ntype T struct{}\n\nfunc (T) M() int { return 3 }\n\ntype U struct{}\n\nfunc (U) M() int { return 4 }\n"
	for name, c := range map[string]struct {
		head string
		want string
	}{
		"nothing":        {base, ""},
		"moved":          {strings.Replace(base, "func A", "// A is one.\n\nvar x int\n\nfunc A", 1), ""},
		"one body":       {strings.Replace(base, "return 2", "return 20", 1), "B"},
		"one of two M":   {strings.Replace(base, "return 4", "return 40", 1), "M"},
		"added":          {base + "\nfunc C() {}\n", "C"},
		"one is removed": {strings.Replace(base, "func A() int { return 1 }\n", "", 1), ""},
	} {
		got, ok, err := e.ChangedFunctions(context.Background(), "p/p.go", []byte(base), []byte(c.head))
		if err != nil || !ok {
			t.Fatalf("%s: %v %v", name, ok, err)
		}
		if (c.want == "" && len(got) != 0) || (c.want != "" && (len(got) != 1 || !got[c.want])) {
			t.Errorf("%s: changed %v, want %q", name, got, c.want)
		}
	}
	if _, ok, err := e.ChangedFunctions(context.Background(), "notes.md", nil, []byte("x")); ok || err != nil {
		t.Errorf("a file no grammar reads: %v %v", ok, err)
	}
}

// TestCheckSecretsNamesOnlyAddedOnes: a credential the change adds is flagged
// without its value; one that was there before, or only moved, is not.
func TestCheckSecretsNamesOnlyAddedOnes(t *testing.T) {
	key := "AKIA" + "Q3EGRTLXP7ZWM5NV"
	old := "package p\n\nconst a = \"" + key + "\"\n"
	if got := CheckSecrets("p/p.go", []byte(old), []byte("package p\n\nvar x int\n\nconst a = \""+key+"\"\n")); len(got) != 0 {
		t.Errorf("a credential that only moved is flagged: %+v", got)
	}
	got := CheckSecrets("p/p.go", []byte("package p\n"), []byte(old))
	if len(got) != 1 || got[0].RuleID != RuleSecretAdded || got[0].Severity != SeverityBlock || got[0].Line != 3 {
		t.Fatalf("an added credential: %+v", got)
	}
	if strings.Contains(got[0].Message, key) {
		t.Errorf("the finding repeats the credential: %s", got[0].Message)
	}
	if got := CheckSecrets("p/p_test.go", nil, []byte(old)); len(got) != 1 || got[0].Severity != SeverityWarn {
		t.Errorf("a test file's credential: %+v", got)
	}
	if got := CheckSecrets("p/p.go", nil, []byte("package p\n\nfunc A() {}\n")); len(got) != 0 {
		t.Errorf("clean code is flagged: %+v", got)
	}
}
