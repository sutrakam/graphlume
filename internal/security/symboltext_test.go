package security

import (
	"strings"
	"testing"
)

func TestRedactSymbolTextRemovesCredentials(t *testing.T) {
	for _, in := range []string{
		`def connect(key="AKIAIOSFODNN7EXAMPLE")`,
		"GITHUB_TOKEN=ghp_0123456789abcdefghijklmnopqrstuvwxyzAB",
	} {
		out := RedactSymbolText(in)
		if strings.Contains(out, "AKIAIOSFODNN7EXAMPLE") || strings.Contains(out, "ghp_0123456789") {
			t.Errorf("RedactSymbolText(%q) = %q, still holds the credential", in, out)
		}
		if !strings.Contains(out, redactPrefix) {
			t.Errorf("RedactSymbolText(%q) = %q, want a visible placeholder, never a silent drop", in, out)
		}
		if again := RedactSymbolText(out); again != out {
			t.Errorf("not idempotent: %q then %q", out, again)
		}
	}
	if got := RedactSymbolText(""); got != "" {
		t.Errorf("RedactSymbolText(\"\") = %q", got)
	}
	if got := RedactSymbolText("func Add(a, b int) int"); got != "func Add(a, b int) int" {
		t.Errorf("a plain signature changed: %q", got)
	}
}
