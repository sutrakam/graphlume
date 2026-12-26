package context

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWantsBehavior(t *testing.T) {
	for q, want := range map[string]bool{
		"validate webhook signatures": true,
		"where are results cached?":   true,
		"webhook":                     false,
		"handlePayment refund":        false,
		"errors.New text":             false,
		`"exact phrase" here`:         false,
		"lock OR lease":               false,
		"hand* over":                  false,
	} {
		if got := WantsBehavior(q); got != want {
			t.Errorf("WantsBehavior(%q) = %v, want %v", q, got, want)
		}
	}
}

func TestBehaves(t *testing.T) {
	in := ParseTask("validate webhook signatures")
	if !slices.Contains(in.Lexicon, "check") {
		t.Fatalf("the lexicon adds no check: %v", in.Lexicon)
	}
	for _, c := range []struct {
		words []string
		want  bool
	}{
		{[]string{"signatures", "webhook"}, true},
		{[]string{"validate"}, false},
		{[]string{"check", "validate"}, false},
		{[]string{"check", "sanitize", "webhook"}, true},
		{[]string{"check", "sanitize", "validator"}, false},
	} {
		if got := in.behaves(c.words); got != c.want {
			t.Errorf("behaves(%v) = %v, want %v", c.words, got, c.want)
		}
	}
	if one := ParseTask("webhook"); !one.behaves([]string{"webhook"}) {
		t.Error("a phrase of one word is refused by its own word")
	}
}

// TestSearchBehaviorRanksByWordsAndCalls: a phrase no single file holds finds
// the definitions that do what it says, and one that says none of its words
// but is called by two of them.
func TestSearchBehaviorRanksByWordsAndCalls(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{
		"hook/verify.go": `package hook

// Verify checks the signature a webhook was sent with.
func Verify(body, sig []byte) bool { return digest(body) == string(sig) }

// Sign makes the signature of an outgoing webhook.
func Sign(body []byte) string { return digest(body) }

func digest(b []byte) string { return string(b) }
`,
		"hook/verify_test.go": `package hook

// TestVerify checks webhook signature refusal.
func TestVerify() { Verify(nil, nil) }
`,
		"pay/refund.go": `package pay

// Refund gives the money back.
func Refund(id string) error { return nil }
`,
	} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reg, _, run := indexFixture(t, root)
	got, err := SearchBehavior(context.Background(), reg, run, "validate webhook signatures", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range got {
		names = append(names, m.Name)
	}
	if len(names) != 3 || !slices.Contains(names[:2], "Verify") || !slices.Contains(names[:2], "Sign") || names[2] != "digest" {
		t.Fatalf("found %v, want Verify and Sign, then digest through their calls", names)
	}
	if got[2].Links != 2 || len(got[2].Words) != 0 {
		t.Errorf("digest is listed as %+v, want two links and no words", got[2])
	}
	again, err := SearchBehavior(context.Background(), reg, run, "validate webhook signatures", 10, nil)
	if err != nil || len(again) != len(got) || again[0].ID != got[0].ID {
		t.Errorf("the same search answered differently: %v %v", again, err)
	}
	none, err := SearchBehavior(context.Background(), reg, run, "validate webhook signatures", 10,
		func(p string) bool { return p == "pay/refund.go" })
	if err != nil || len(none) != 0 {
		t.Errorf("a file filter was ignored: %v %v", none, err)
	}
	some, err := SearchBehavior(context.Background(), reg, run, "money back for a webhook", 10,
		func(p string) bool { return p == "pay/refund.go" })
	if err != nil || len(some) != 1 || some[0].Name != "Refund" {
		t.Errorf("within one file: %v %v, want Refund", some, err)
	}
	tests, err := SearchBehavior(context.Background(), reg, run, "webhook signature test", 10, nil)
	if err != nil || !slices.ContainsFunc(tests, func(m BehaviorMatch) bool { return m.Name == "TestVerify" }) {
		t.Errorf("a phrase that asks for tests finds none: %v %v", tests, err)
	}
}
