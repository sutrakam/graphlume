package cli

import (
	"regexp"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

// buildWorkflow is the reusable workflow that builds, checks and attests the
// release archives. The tests that read the build lines read it.
const buildWorkflow = ".github/workflows/build-release.yml"

// The build is a reusable workflow: no triggers of its own, no cache, only the
// permissions to read the code and attest, and the Go version release.yml uses.
func TestBuildReleaseIsAReusableWorkflowWithoutCache(t *testing.T) {
	b := repoFile(t, buildWorkflow)
	for _, want := range []string{
		"workflow_call:",
		"cache: false",
		"permissions: {}",
		"contents: read",
		"id-token: write",
		"attestations: write",
		"actions/attest-build-provenance@v4",
		"dist/*.tar.gz",
		"dist/*.zip",
		"dist/graphlume.exe",
		"./scripts/release/verify-stamp.sh",
		"actions/upload-artifact@v7",
		"name: graphlume-release-${{ inputs.version }}",
		"go run ./cmd/graphlume licenses --gate\n",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("build-release.yml lacks %q", want)
		}
	}
	for _, bad := range []string{"cache: true", "workflow_dispatch", "push:", "contents: write", "secrets.", "gh release upload", "softprops"} {
		if strings.Contains(b, bad) {
			t.Errorf("build-release.yml must not contain %q: the build holds no publishing credential and is not triggered on its own", bad)
		}
	}
	goVer := regexp.MustCompile(`GO_VERSION: "([^"]+)"`)
	rel := repoFile(t, ".github/workflows/release.yml")
	if a, c := goVer.FindStringSubmatch(b), goVer.FindStringSubmatch(rel); a == nil || c == nil || a[1] != c[1] {
		t.Errorf("GO_VERSION differs between build-release.yml (%v) and release.yml (%v)", a, c)
	}
}

// release.yml calls the build, publishes what it built and leaves the archives
// to it: it builds nothing, attests no archive, and every channel job waits
// for the publish job.
func TestReleaseWorkflowCallsTheReusableBuild(t *testing.T) {
	wf := repoFile(t, ".github/workflows/release.yml")
	build := workflowJob(t, wf, "build")
	for _, want := range []string{"uses: ./.github/workflows/build-release.yml", "version: ${{ needs.vars.outputs.version }}", "needs: [verify, vars]"} {
		if !strings.Contains(build, want) {
			t.Errorf("release.yml build job lacks %q", want)
		}
	}
	pub := workflowJob(t, wf, "publish")
	for _, want := range []string{"needs: [vars, build]", "sha256sum -c SHA256SUMS", "actions/download-artifact@v8", "softprops/action-gh-release", "contents: write", "CHANGELOG.md"} {
		if !strings.Contains(pub, want) {
			t.Errorf("release.yml publish job lacks %q", want)
		}
	}
	for _, bad := range []string{"go build", "go run", "setup-go"} {
		if strings.Contains(pub, bad) || strings.Contains(build, bad) {
			t.Errorf("release.yml builds in the caller (%q); the build belongs in build-release.yml", bad)
		}
	}
	prov := workflowJob(t, wf, "provenance")
	if strings.Contains(prov, "(archives)") || strings.Contains(prov, "dist/*.tar.gz") {
		t.Error("the provenance job attests the archives again; build-release.yml's attestation is the one that carries the build signer")
	}
	for _, want := range []string{"cosign sign-blob", "dist/SHA256SUMS", "Attest Build Provenance (SBOMs)"} {
		if !strings.Contains(prov, want) {
			t.Errorf("the provenance job lacks %q", want)
		}
	}
	if strings.Contains(wf, "needs.release.") || regexp.MustCompile(`needs: \[?release[],]`).MatchString(wf) || strings.Contains(wf, "needs: release\n") {
		t.Error("a job still waits for the removed release job")
	}
	// Every job that publishes waits for publish, so nothing reaches a channel
	// from a release that failed to build or attest.
	for _, job := range []string{"provenance", "bundle", "homebrew", "scoop", "winget", "npm", "pypi", "linux-packages", "aur-nix", "image"} {
		if !strings.Contains(workflowJob(t, wf, job), "needs: publish\n") {
			t.Errorf("job %s does not wait for publish", job)
		}
	}
}

// The release builds one pack per platform from the pins, compiles their
// digests into every binary, and lays out the full edition from them.
func TestBuildReleaseShipsPacksAndTheFullEdition(t *testing.T) {
	b := repoFile(t, buildWorkflow)
	if got := indexer.PackFileName("${VERSION}", "linux/amd64"); got != "graphlume-toolchains_${VERSION}_linux_amd64.tar.gz" {
		t.Fatalf("PackFileName = %s", got)
	}
	for _, want := range []string{
		"for platform in " + strings.Join(indexer.PackPlatforms, " ") + "; do",
		`"$PACK_BIN" indexers bundle --platform "$platform" --out "dist/$name"`,
		`name="graphlume-toolchains_${VERSION}_${platform/\//_}.tar.gz"`,
		`echo "PACK_DIGESTS=$digests" >> "$GITHUB_ENV"`,
		`ipkg="github.com/satyendrakumarsingh/graphlume/internal/indexer"`,
		"-X ${ipkg}.packVersion=${VERSION} -X ${ipkg}.packDigests=${PACK_DIGESTS}",
		"for t in darwin_amd64 darwin_arm64 linux_amd64 linux_arm64 windows_amd64 windows_arm64; do",
		`"$PACK_BIN" indexers stage --from "dist/graphlume-toolchains_${VERSION}_${t}.tar.gz" --into "${full}/share/graphlume/toolchains"`,
		`tar -czf "dist/graphlume-full_${VERSION}_${t}.tar.gz" -C "$full" bin share LICENSE NOTICE README.md THIRD_PARTY.md`,
		`zip -qr "../graphlume-full_${VERSION}_${t}.zip" bin share LICENSE NOTICE README.md THIRD_PARTY.md`,
	} {
		if !strings.Contains(b, want) {
			t.Errorf("build-release.yml lacks %q", want)
		}
	}
	// Packs are built before the binaries that record their digests.
	if strings.Index(b, "indexers bundle --platform") > strings.Index(b, "-X ${ipkg}.packDigests") {
		t.Error("the binaries are built before the packs whose digests they record")
	}
}
