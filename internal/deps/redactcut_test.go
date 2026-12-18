package deps

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestDeclarationCutNeverKeepsACredentialPrefix: a dependency's declaration
// longer than the limit is redacted before it is cut.
func TestDeclarationCutNeverKeepsACredentialPrefix(t *testing.T) {
	const secret = "ghp_FAKEfakeFAKEfakeFAKEfakeFAKEfake0000" // obviously fake
	for keep := 1; keep <= len(secret)+1; keep++ {
		head := "def connect(a=1, "
		line := head + strings.Repeat("b", maxDeclChars-keep-len(head)-len(`=2, v="`)) + `=2, v="` + secret + `", z=3):`
		got := declaration([]string{line, "    pass"}, 1, model.KindFunction, true)
		if n := utf8.RuneCountInString(got); n > maxDeclChars {
			t.Fatalf("%d characters kept, limit %d", n, maxDeclChars)
		}
		for k := 5; k <= len(secret); k++ {
			if strings.Contains(got, secret[:k]) {
				t.Fatalf("%d byte(s) of the credential before the cut: %q is kept in %q", keep, secret[:k], got)
			}
		}
	}
}

// TestClipDeclLeavesShortTextToRedact: text under the limit is redacted and
// not cut; text over it ends with the ellipsis.
func TestClipDeclLeavesShortTextToRedact(t *testing.T) {
	if got := clipDecl("func Add(a, b int) int"); got != "func Add(a, b int) int" {
		t.Fatalf("a plain declaration changed: %q", got)
	}
	long := clipDecl(strings.Repeat("a", maxDeclChars+50))
	if utf8.RuneCountInString(long) != maxDeclChars || !strings.HasSuffix(long, "…") {
		t.Fatalf("long declaration = %q", long)
	}
	if got := clipDecl(`key = "AKIAFAKEFAKEFAKE0000"`); strings.Contains(got, "AKIAFAKE") {
		t.Fatalf("a short declaration kept its credential: %q", got)
	}
}
