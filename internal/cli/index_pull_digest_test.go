package cli

import (
	"strings"
	"testing"
)

// TestPullRecordDigestIsNormalised: the proof record names the digest the
// download was verified against, whatever spacing or case --digest had.
func TestPullRecordDigestIsNormalised(t *testing.T) {
	hex := strings.Repeat("ab", 32)
	for _, in := range []string{hex, "sha256:" + hex, "  SHA256:" + strings.ToUpper(hex) + " \n"} {
		if got := pullRecordDigest(in); got != "sha256:"+hex {
			t.Errorf("pullRecordDigest(%q) = %q, want sha256:%s", in, got, hex)
		}
	}
}
