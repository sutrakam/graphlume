package cli

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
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
		if !regexp.MustCompile(`-tags "?(\S+,)?embedmodel\b`).MatchString(line) {
			t.Errorf("a release build lacks -tags embedmodel: %s", strings.TrimSpace(line))
		}
		// And the tags that choose the grammars: without them gotreesitter
		// embeds every grammar it carries, the copyleft ones among them.
		if !regexp.MustCompile(`-tags "(cgo_parser,)?\$grammar_tags,embedmodel"`).MatchString(line) {
			t.Errorf("a release build lacks the grammar tags ($grammar_tags): %s", strings.TrimSpace(line))
		}
	}
	if builds != 13 {
		t.Errorf("found %d release go build lines after the model step, want 13", builds)
	}
	step := b[cross:]
	tags := strings.Index(step, `grammar_tags="$(scripts/grammar-tags.sh)"`)
	first := strings.Index(step, "go build")
	check := strings.Index(step, "go run ./scripts/release/checkgrammars")
	remove := strings.Index(step, "rm -rf dist/darwin_amd64")
	if tags < 0 || tags > first {
		t.Error("the cross-compile step does not set grammar_tags from scripts/grammar-tags.sh before its first build")
	}
	if check < 0 || check < strings.LastIndex(step, "go build") || check > remove {
		t.Error("the cross-compile step does not run scripts/release/checkgrammars after the last build and before the binaries are removed")
	} else {
		checked := step[check:remove]
		for _, m := range regexp.MustCompile(`-o (dist/\S+/graphlume(?:\.exe)?) `).FindAllStringSubmatch(step, -1) {
			if !strings.Contains(checked, m[1]) {
				t.Errorf("checkgrammars is not run on %s", m[1])
			}
		}
		if !strings.Contains(checked, "dist/universal_mac/graphlume") {
			t.Error("checkgrammars is not run on the universal macOS binary")
		}
	}
	if gate := strings.Index(b, "- name: Check the Grammar Set"); gate < 0 || gate > cross ||
		!strings.Contains(b[gate:cross], `GRAPHLUME_REQUIRE_RELEASE_GRAMMARS: "1"`) ||
		!strings.Contains(b[gate:cross], `go test -count=1 -tags "$(scripts/grammar-tags.sh)" ./internal/grammarset/`) {
		t.Error("build-release.yml does not test the grammar set under the release tags before the cross-compile step")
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
		if !strings.Contains(d, `ARG GO_TAGS=""`) ||
			!strings.Contains(d, `GOARCH="${TARGETARCH}" go build -tags "$(sh scripts/grammar-tags.sh)${GO_TAGS:+,${GO_TAGS}}"`) {
			t.Errorf("%s does not build its binary with the grammar tags and ${GO_TAGS}", df)
		}
		// No build in an image is made without the grammar tags.
		for _, line := range strings.Split(d, "\n") {
			if strings.Contains(line, "go build") && !strings.Contains(line, "scripts/grammar-tags.sh") {
				t.Errorf("%s builds without the grammar tags: %s", df, strings.TrimSpace(line))
			}
		}
	}
	if rules := parseDockerignore(repoFile(t, ".dockerignore")); dockerignored(rules, "scripts/grammar-tags.sh") ||
		dockerignored(rules, "internal/grammarset/grammars.tsv") {
		t.Error(".dockerignore leaves scripts/grammar-tags.sh or internal/grammarset/grammars.tsv out of the build context")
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
		"CGO_ENABLED=0 GOOS=freebsd GOARCH=arm64 go build",
		`"dist/graphlume_${VERSION}_freebsd_arm64.tar.xz"`,
		"--binary dist/freebsd_arm64/graphlume",
		"go version -m dist/freebsd_arm64/graphlume",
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

// The images build `go build ./cmd/graphlume` from the Docker context, and the
// binary embeds the skill files under packaging/. Every non-test Go file under
// packaging/, and every file its //go:embed lines name, stays in the context.
func TestBuildReleaseImageContextKeepsEmbeddedFiles(t *testing.T) {
	parallelTest(t)
	rules := parseDockerignore(repoFile(t, ".dockerignore"))
	root := filepath.Join("..", "..")
	var need []string
	goFiles, err := filepath.Glob(filepath.Join(root, "packaging", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, gf := range goFiles {
		if strings.HasSuffix(gf, "_test.go") {
			continue
		}
		rel, _ := filepath.Rel(root, gf)
		need = append(need, filepath.ToSlash(rel))
		src, err := os.ReadFile(gf)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`(?m)^//go:embed (.+)$`).FindAllStringSubmatch(string(src), -1) {
			for _, pat := range strings.Fields(m[1]) {
				pat = strings.TrimPrefix(pat, "all:")
				hits, err := filepath.Glob(filepath.Join(filepath.Dir(gf), filepath.FromSlash(pat)))
				if err != nil || len(hits) == 0 {
					t.Fatalf("%s: //go:embed %s matches nothing", gf, pat)
				}
				for _, h := range hits {
					err := filepath.WalkDir(h, func(p string, d fs.DirEntry, err error) error {
						if err != nil || d.IsDir() {
							return err
						}
						r, _ := filepath.Rel(root, p)
						need = append(need, filepath.ToSlash(r))
						return nil
					})
					if err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
	if len(need) < 2 {
		t.Fatalf("found no embedded files under packaging/: %v", need)
	}
	for _, p := range need {
		if dockerignored(rules, p) {
			t.Errorf(".dockerignore leaves %s out of the image build context, and the Go build needs it", p)
		}
	}
}

// dockerRule is one .dockerignore line: a pattern, and whether it re-includes.
type dockerRule struct {
	re      *regexp.Regexp
	include bool
}

// parseDockerignore reads .dockerignore the way Docker does: patterns are
// anchored at the context root, `**` crosses directories, `*` and `?` do not,
// and a leading `!` re-includes.
func parseDockerignore(s string) []dockerRule {
	var rules []dockerRule
	for _, line := range strings.Split(s, "\n") {
		l := strings.TrimSpace(line)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		r := dockerRule{}
		if strings.HasPrefix(l, "!") {
			r.include, l = true, strings.TrimSpace(l[1:])
		}
		l = strings.TrimSuffix(strings.TrimPrefix(path.Clean("/"+l), "/"), "/")
		var b strings.Builder
		b.WriteString("^")
		for i := 0; i < len(l); i++ {
			switch {
			case strings.HasPrefix(l[i:], "**/"):
				b.WriteString("(.*/)?")
				i += 2
			case strings.HasPrefix(l[i:], "**"):
				b.WriteString(".*")
				i++
			case l[i] == '*':
				b.WriteString("[^/]*")
			case l[i] == '?':
				b.WriteString("[^/]")
			default:
				b.WriteString(regexp.QuoteMeta(l[i : i+1]))
			}
		}
		b.WriteString("$")
		r.re = regexp.MustCompile(b.String())
		rules = append(rules, r)
	}
	return rules
}

// dockerignored reports whether p (slash-separated, from the context root) is
// left out: the last rule matching p or one of its parent directories wins.
func dockerignored(rules []dockerRule, p string) bool {
	out := false
	for _, r := range rules {
		for q := p; q != "." && q != "/" && q != ""; q = path.Dir(q) {
			if r.re.MatchString(q) {
				out = !r.include
				break
			}
		}
	}
	return out
}

// Every macOS, Linux and FreeBSD archive carries gl, the short name, as a link
// to graphlume made just before it is packed; the zip keeps it a link (-y).
func TestUnixArchivesShipGLSymlink(t *testing.T) {
	parallelTest(t)
	b := repoFile(t, buildWorkflow)
	archives := 0
	for _, line := range strings.Split(b, "\n") {
		m := regexp.MustCompile(`tar -cf - -C (dist/\S+) graphlume `).FindStringSubmatch(line)
		if m == nil {
			continue
		}
		archives++
		if !strings.Contains(line, "ln -sf graphlume "+m[1]+"/gl && ") || !strings.Contains(line, " graphlume gl LICENSE") {
			t.Errorf("archive of %s does not ship the gl link:\n%s", m[1], line)
		}
	}
	if archives == 0 {
		t.Fatal("found no Unix archive in build-release.yml")
	}
	if !strings.Contains(b, `ln -sf graphlume gl && zip -qry "../graphlume-mac.zip" graphlume gl `) {
		t.Error("graphlume-mac.zip does not ship the gl link")
	}
}
