package cli

import (
	"regexp"
	"strings"
	"testing"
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
