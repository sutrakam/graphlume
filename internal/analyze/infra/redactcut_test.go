package infra

import (
	"strings"
	"testing"
)

// TestSafeNeverKeepsACredentialPrefix: a field longer than the field limit
// is redacted before it is cut, so a credential the cut goes through leaves
// none of its bytes.
func TestSafeNeverKeepsACredentialPrefix(t *testing.T) {
	const secret = "ghp_FAKEfakeFAKEfakeFAKEfakeFAKEfake0000" // obviously fake
	for keep := 1; keep <= len(secret)+1; keep++ {
		head := "/app --flag "
		in := head + strings.Repeat("x", maxFieldBytes-keep-len(head)-1) + " " + secret + " --verbose"
		got := safe(in)
		if len(got) > maxFieldBytes {
			t.Fatalf("%d bytes kept, limit %d", len(got), maxFieldBytes)
		}
		for k := 5; k <= len(secret); k++ {
			if strings.Contains(got, secret[:k]) {
				t.Fatalf("%d byte(s) of the credential before the cut: %q is kept in %q", keep, secret[:k], got)
			}
		}
	}
	if got := safe("  /app --port 8080  "); got != "/app --port 8080" {
		t.Fatalf("a plain field changed: %q", got)
	}
}
