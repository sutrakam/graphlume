package parse

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Obviously fake credentials, long enough to be cut by a length limit.
const (
	fakeGitHubToken = "ghp_FAKEfakeFAKEfakeFAKEfakeFAKEfake0000"
	fakeAWSKeyID    = "AKIAFAKEFAKEFAKE0000"
)

// storedText is what the index keeps of a signature or doc: every write path
// passes it through security.RedactSymbolText.
func storedText(s string) string { return security.RedactSymbolText(s) }

// leaks reports the longest prefix of secret, at least min bytes, found in s.
func leaks(s, secret string, min int) string {
	for n := len(secret); n >= min; n-- {
		if strings.Contains(s, secret[:n]) {
			return secret[:n]
		}
	}
	return ""
}

// placeholderAt reports whether s holds a redaction placeholder, or ends in
// the start of one the length limit cut.
func placeholderAt(s string) bool {
	const head = "[REDACTED:"
	if strings.Contains(s, head) {
		return true
	}
	for k := len(head) - 1; k > 0; k-- {
		if strings.HasSuffix(s, head[:k]) {
			return true
		}
	}
	return false
}

// TestSignatureCutNeverKeepsASecretPrefix: a credential in a default value
// that straddles the signature's length limit is redacted whole. Cut first,
// its first bytes no longer look like a credential and were stored as text.
func TestSignatureCutNeverKeepsASecretPrefix(t *testing.T) {
	for _, secret := range []string{fakeGitHubToken, fakeAWSKeyID} {
		for _, param := range []string{"v", "token"} {
			// Every position of the cut inside the secret, and just after it.
			for keep := 1; keep <= len(secret)+1; keep++ {
				head := "def connect(" + param + `="`
				pad := maxSignatureBytes - keep - len(head) - len("a=1, ")
				src := "def connect(a=1, " + strings.Repeat("b", pad-len("=2, ")) + "=2, " + param + `="` + secret + `", z=3):` + "\n    pass\n"
				sig := declarationSignature([]byte(src), strings.Index(src, "connect"))
				if len(sig) > maxSignatureBytes {
					t.Fatalf("signature is %d bytes", len(sig))
				}
				got := storedText(sig)
				if p := leaks(got, secret, 5); p != "" {
					t.Fatalf("%s=…, %d byte(s) of the secret before the cut: stored signature keeps %q\n%s", param, keep, p, got)
				}
				if keep <= len(secret) && !placeholderAt(got) {
					t.Fatalf("%s=…, %d byte(s) before the cut: no placeholder in %q", param, keep, got)
				}
			}
		}
	}
}

// TestDocCutNeverKeepsASecretPrefix: a credential quoted in a doc comment
// that straddles the doc's length limit is redacted whole.
func TestDocCutNeverKeepsASecretPrefix(t *testing.T) {
	for _, secret := range []string{fakeGitHubToken, fakeAWSKeyID} {
		for keep := 1; keep <= len(secret)+1; keep++ {
			lead := "Connect with "
			doc := lead + strings.Repeat("x", maxDocChars-keep-len(lead)-1) + " " + secret + " and more words after it."
			got := storedText(firstParagraph([]string{doc}))
			if p := leaks(got, secret, 5); p != "" {
				t.Fatalf("%d byte(s) of the secret before the cut: stored doc keeps %q\n%s", keep, p, got)
			}
			if keep <= len(secret) && !placeholderAt(got) {
				t.Fatalf("%d byte(s) before the cut: no placeholder in %q", keep, got)
			}
		}
	}
}

// TestRationaleCutNeverKeepsASecretPrefix: the same for a rationale comment.
func TestRationaleCutNeverKeepsASecretPrefix(t *testing.T) {
	for keep := 1; keep <= len(fakeGitHubToken)+1; keep++ {
		lead := "// NOTE: "
		note := lead + strings.Repeat("x", maxRationaleChars-keep-len("NOTE: ")-1) + " " + fakeGitHubToken + " rotates monthly"
		src := "func Connect() {\n\t" + note + "\n}\n"
		syms := []model.Symbol{{Name: "Connect", Kind: model.KindFunction,
			Range: model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 3}}}}
		attachRationale("go", splitLines([]byte(src)), syms)
		got := storedText(syms[0].Doc)
		if got == "" {
			t.Fatal("no rationale captured")
		}
		if p := leaks(got, fakeGitHubToken, 5); p != "" {
			t.Fatalf("%d byte(s) of the secret before the cut: stored rationale keeps %q\n%s", keep, p, got)
		}
	}
}

// TestUncutTextIsLeftForTheWritePath: text under the limits is not changed
// here; redacting it stays the write path's job.
func TestUncutTextIsLeftForTheWritePath(t *testing.T) {
	src := `def connect(v="` + fakeGitHubToken + `"):` + "\n    pass\n"
	if sig := declarationSignature([]byte(src), 4); !strings.Contains(sig, fakeGitHubToken) {
		t.Errorf("a short signature was changed by the parser: %q", sig)
	}
	if doc := firstParagraph([]string{"Uses " + fakeGitHubToken}); !strings.Contains(doc, fakeGitHubToken) {
		t.Errorf("a short doc was changed by the parser: %q", doc)
	}
}
