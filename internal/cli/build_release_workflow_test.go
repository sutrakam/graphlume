package cli

import (
	"regexp"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/indexer"
)

// buildWorkflow is the reusable workflow that builds, checks and attests the
// release archives. The tests that read the build lines read it.
const buildWorkflow = ".github/workflows/build-release.yml"

// The build is a reusable workflow: no triggers of its own, no cache, only the
// permissions to read the code and attest, and the Go version release.yml uses.
func TestBuildReleaseIsAReusableWorkflowWithoutCache(t *testing.T) {
	parallelTest(t)
	b := unpinActions(repoFile(t, buildWorkflow))
	for _, want := range []string{
		"workflow_call:",
		"cache: false",
		"permissions: {}",
		"contents: read",
		"id-token: write",
		"attestations: write",
		"actions/attest-build-provenance@v4",
		"dist/*.tar.xz",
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
	parallelTest(t)
	wf := unpinActions(repoFile(t, ".github/workflows/release.yml"))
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
	for _, job := range []string{"provenance", "bundle", "homebrew", "scoop", "winget", "npm", "pypi", "linux-packages", "aur-nix", "image", "image-full"} {
		if !strings.Contains(workflowJob(t, wf, job), "needs: publish\n") {
			t.Errorf("job %s does not wait for publish", job)
		}
	}
}

// The release builds one pack per platform from the pins and compiles their
// digests into every binary. The packs are the offline pack (install.sh
// --full); there is no separate full-edition archive.
func TestBuildReleaseShipsPacksAndNoFullEdition(t *testing.T) {
	parallelTest(t)
	b := repoFile(t, buildWorkflow)
	if got := indexer.PackFileName("${VERSION}", "linux/amd64"); got != "graphlume-toolchains_${VERSION}_linux_amd64.tar.gz" {
		t.Fatalf("PackFileName = %s", got)
	}
	for _, want := range []string{
		"for platform in " + strings.Join(indexer.PackPlatforms, " ") + "; do",
		`"$PACK_BIN" indexers bundle --platform "$platform" --out "dist/$name"`,
		`name="graphlume-toolchains_${VERSION}_${platform/\//_}.tar.gz"`,
		`echo "PACK_DIGESTS=$digests" >> "$GITHUB_ENV"`,
		`ipkg="github.com/sutrakam/graphlume/internal/indexer"`,
		"-X ${ipkg}.packVersion=${VERSION} -X ${ipkg}.packDigests=${PACK_DIGESTS}",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("build-release.yml lacks %q", want)
		}
	}
	for _, gone := range []string{"graphlume-full_", "indexers stage", "share/graphlume/toolchains"} {
		if strings.Contains(b, gone) {
			t.Errorf("build-release.yml still builds the full edition (%q)", gone)
		}
	}
	// Packs are built before the binaries that record their digests.
	if strings.Index(b, "indexers bundle --platform") > strings.Index(b, "-X ${ipkg}.packDigests") {
		t.Error("the binaries are built before the packs whose digests they record")
	}
}

// Every release binary carries the semantic model: build-model.sh runs before
// the cross-compile step, and every go build there has the embedmodel tag.
// The archives and the packs are attested, uploaded and published.
func TestBuildReleaseEmbedsTheModelAndShipsXz(t *testing.T) {
	parallelTest(t)
	b := repoFile(t, buildWorkflow)
	model := strings.Index(b, "run: scripts/release/build-model.sh\n")
	cross := strings.Index(b, "- name: Cross-compile Multi-arch Targets")
	if model < 0 || cross < 0 || model > cross {
		t.Fatalf("build-release.yml does not run scripts/release/build-model.sh before the cross-compile step (at %d, %d)", model, cross)
	}
	builds := 0
	for _, line := range strings.Split(b[cross:], "\n") {
		if !strings.Contains(line, "go build") {
			continue
		}
		builds++
		if !regexp.MustCompile(`-tags (\S+,)?embedmodel\b`).MatchString(line) {
			t.Errorf("a release build lacks -tags embedmodel: %s", strings.TrimSpace(line))
		}
	}
	if builds != 12 {
		t.Errorf("found %d release go build lines after the model step, want 12", builds)
	}
	for _, want := range []string{"dist/*.tar.xz\n            dist/*.tar.gz\n            dist/*.zip"} {
		if strings.Count(b, want) != 2 {
			t.Errorf("build-release.yml does not attest and upload %q", want)
		}
	}
	pub := workflowJob(t, repoFile(t, ".github/workflows/release.yml"), "publish")
	if !strings.Contains(pub, "dist/*.tar.xz\n            dist/*.tar.gz\n") {
		t.Error("release.yml's publish job does not publish the .tar.xz archives and the .tar.gz packs")
	}
}

// The model is rebuilt from the pinned upstream weights wherever a workflow
// needs it; no workflow downloads it from a models-v1 release, which is never
// published. The images build with GO_TAGS=embedmodel after build-model.sh.
func TestWorkflowsBuildTheModelInsteadOfDownloadingIt(t *testing.T) {
	parallelTest(t)
	for _, wf := range []string{"ci.yml", "release.yml", "build-release.yml", "weekly.yml", "graphlume-gate.yml"} {
		if y := repoFile(t, ".github/workflows/"+wf); strings.Contains(y, "models-v1") {
			t.Errorf("%s still names the models-v1 release", wf)
		}
	}
	for _, wf := range []string{"ci.yml", "release.yml"} {
		y := repoFile(t, ".github/workflows/"+wf)
		if !strings.Contains(y, `scripts/release/build-model.sh --out "$RUNNER_TEMP/blink-code-16m-int8.glsm"`) {
			t.Errorf("%s does not build the model for the zero-egress gate with build-model.sh --out", wf)
		}
	}
	rel := repoFile(t, ".github/workflows/release.yml")
	for _, job := range []string{"image", "image-full"} {
		j := workflowJob(t, rel, job)
		model := strings.Index(j, "run: scripts/release/build-model.sh\n")
		build := strings.Index(j, "uses: docker/build-push-action@")
		if model < 0 || build < 0 || model > build {
			t.Errorf("release.yml's %s job does not run build-model.sh before building the image", job)
		}
		if !strings.Contains(j, "GO_TAGS=embedmodel") {
			t.Errorf("release.yml's %s job does not build with GO_TAGS=embedmodel", job)
		}
	}
	for _, df := range []string{"Dockerfile", "Dockerfile.full"} {
		d := repoFile(t, df)
		if !strings.Contains(d, `ARG GO_TAGS=""`) || !strings.Contains(d, `GOARCH="${TARGETARCH}" go build -tags "${GO_TAGS}"`) {
			t.Errorf("%s does not build its binary with -tags \"${GO_TAGS}\"", df)
		}
	}
	for _, line := range strings.Split(repoFile(t, ".dockerignore"), "\n") {
		l := strings.TrimSpace(line)
		if l != "" && !strings.HasPrefix(l, "#") && !strings.HasPrefix(l, "!") &&
			(strings.Contains(l, "glsm") || strings.HasPrefix("internal/semantic/builtin", strings.TrimSuffix(l, "/"))) {
			t.Errorf(".dockerignore leaves the built-in model out of the build context: %s", l)
		}
	}
}

// The release also builds the 32-bit and FreeBSD targets, as pure-Go archives
// the installers ask for by name, and the licence gate checks each binary.
func TestBuildReleaseBuildsExtraTargets(t *testing.T) {
	b := repoFile(t, buildWorkflow)
	for _, want := range []string{
		"CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build",
		"CGO_ENABLED=0 GOOS=linux GOARCH=386 go build",
		"CGO_ENABLED=0 GOOS=windows GOARCH=386 go build",
		"CGO_ENABLED=0 GOOS=freebsd GOARCH=amd64 go build",
		`"dist/graphlume_${VERSION}_linux_armv7.tar.xz"`,
		`"dist/graphlume_${VERSION}_linux_386.tar.xz"`,
		`"../graphlume_${VERSION}_windows_386.zip"`,
		`"dist/graphlume_${VERSION}_freebsd_amd64.tar.xz"`,
		"--binary dist/linux_armv7/graphlume",
		"--binary dist/windows_386/graphlume.exe",
		"--binary dist/freebsd_amd64/graphlume",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("build-release.yml lacks %q", want)
		}
	}
}
