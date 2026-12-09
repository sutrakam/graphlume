package cli

import (
	"strings"
	"testing"
)

// The verify commands in the docs are run for real every week by
// scripts/release/verify-published.sh. F7 (a broken --repo form in
// SECURITY.md) would have failed this.
func TestVerifyPublishedRunsTheDocumentedCommands(t *testing.T) {
	parallelTest(t)
	s := repoFile(t, "scripts/release/verify-published.sh")
	for _, want := range []string{
		"cosign verify-blob",
		`--certificate-identity "https://github.com/${REPO}/.github/workflows/release.yml@refs/tags/${TAG}"`,
		"--certificate-oidc-issuer https://token.actions.githubusercontent.com",
		`gh attestation verify "$ARCHIVE" --repo "$REPO"`,
		`--signer-workflow "${REPO}/.github/workflows/build-release.yml"`,
		`--source-ref "refs/tags/${TAG}"`,
		"--deny-self-hosted-runners",
		"install.sh",
		"verified with cosign",
		`ARCHIVE="graphlume_${TAG}_linux_amd64.tar.xz"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("verify-published.sh lacks %q", want)
		}
	}
	for _, doc := range []string{"docs/operations/verifying-a-release.md", ".github/SECURITY.md"} {
		d := repoFile(t, doc)
		if strings.Contains(d, "--repo github.com/") {
			t.Errorf("%s uses the --repo github.com/OWNER/NAME form gh rejects", doc)
		}
		if strings.Contains(d, "gh attestation verify") && !strings.Contains(d, "--signer-workflow") {
			t.Errorf("%s verifies an attestation without pinning the signer workflow", doc)
		}
	}
	if !strings.Contains(repoFile(t, ".github/workflows/weekly.yml"), "scripts/release/verify-published.sh") {
		t.Error("weekly.yml does not run verify-published.sh")
	}
}
