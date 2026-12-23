package security

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Obviously fake credentials.
const (
	fakeGitHubToken = "ghp_FAKEfakeFAKEfakeFAKEfakeFAKEfake0000"
	fakeAWSKeyID    = "AKIAFAKEFAKEFAKE0000"
)

// TestRedactCutNeverKeepsPartOfACredential: wherever the cut falls, the
// result holds no run of a credential's bytes, and is what Redact makes of
// the whole text up to the same point.
func TestRedactCutNeverKeepsPartOfACredential(t *testing.T) {
	for _, secret := range []string{fakeGitHubToken, fakeAWSKeyID} {
		text := "connect(a, b, v=\"" + secret + "\", retries=3) and then " + secret + " again, done"
		whole, _ := Redact(text)
		if strings.Contains(whole, secret[:5]) {
			t.Fatalf("Redact left the credential in %q", whole)
		}
		for n := 0; n <= len(text)+1; n++ {
			got := RedactCut(text, n)
			for k := 5; k <= len(secret); k++ {
				if strings.Contains(got, secret[:k]) {
					t.Fatalf("n=%d: %q keeps %q", n, got, secret[:k])
				}
			}
			if !strings.HasPrefix(whole, got) {
				t.Fatalf("n=%d: %q is not the start of the redacted whole %q", n, got, whole)
			}
			// Cutting first is what leaks; make sure the test would see it.
			if cut, _ := Redact(text[:min(n, len(text))]); strings.HasPrefix(whole, cut) != (cut == got) {
				t.Fatalf("n=%d: cut-then-redact %q, redact-then-cut %q", n, cut, got)
			}
		}
	}
}

// TestRedactCutWithoutCredentialsIsACut: plain text is only cut, on a rune
// boundary, and text under the limit is only redacted.
func TestRedactCutWithoutCredentialsIsACut(t *testing.T) {
	text := "func Add(a, b int) int // sums née values"
	for n := 0; n <= len(text)+2; n++ {
		got := RedactCut(text, n)
		if !strings.HasPrefix(text, got) || len(got) > n || !utf8.ValidString(got) {
			t.Fatalf("n=%d: %q", n, got)
		}
		if n <= len(text) && len(got) < n-1 {
			t.Fatalf("n=%d: cut to %d bytes", n, len(got))
		}
	}
	short := `key="` + fakeAWSKeyID + `"`
	if want, _ := Redact(short); RedactCut(short, 1000) != want {
		t.Fatalf("RedactCut over the length = %q, want %q", RedactCut(short, 1000), want)
	}
}

// TestRedactCutRunesCountsCharacters: the limit is in characters, not bytes.
func TestRedactCutRunesCountsCharacters(t *testing.T) {
	text := strings.Repeat("é", 10) + " " + fakeGitHubToken + " tail"
	for n := 0; n <= utf8.RuneCountInString(text)+1; n++ {
		got := RedactCutRunes(text, n)
		if strings.Contains(got, fakeGitHubToken[:5]) {
			t.Fatalf("n=%d: %q keeps the start of the credential", n, got)
		}
		if n <= 10 && got != strings.Repeat("é", n) {
			t.Fatalf("n=%d: %q", n, got)
		}
	}
}
