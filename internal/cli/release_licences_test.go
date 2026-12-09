package cli

import (
	"strings"
	"testing"
)

// Every archive carries the licence inventory beside LICENSE and NOTICE, and
// the release job runs the gate before it builds and against what it built.
func TestReleaseShipsAndGatesTheLicenceInventory(t *testing.T) {
	parallelTest(t)
	for _, a := range workflowArchives(t) {
		found := false
		for _, m := range a.members {
			found = found || m == "THIRD_PARTY.md"
		}
		if !found {
			t.Errorf("%s does not pack THIRD_PARTY.md: %v", a.name, a.members)
		}
	}
	wf := repoFile(t, buildWorkflow)
	if !strings.Contains(wf, "go run ./cmd/graphlume licenses --gate\n") {
		t.Error("build-release.yml does not run the licence gate before building")
	}
	for _, bin := range []string{"dist/darwin_amd64/graphlume", "dist/linux_arm64_cgo/graphlume", "dist/windows_amd64/graphlume.exe"} {
		if !strings.Contains(wf, "--binary "+bin) {
			t.Errorf("build-release.yml does not check %s against THIRD_PARTY.md", bin)
		}
	}
	if !strings.Contains(wf, "github.com/google/go-licenses/v2@v2.0.1") {
		t.Error("build-release.yml has no go-licenses cross-check")
	}
}

// The container image is FROM scratch: the binary, the CA bundle and the
// licence files. The bundle is Mozilla's (MPL-2.0) and ships its own notice.
func TestImageNoticeShipsInTheImage(t *testing.T) {
	parallelTest(t)
	df := repoFile(t, "Dockerfile")
	if !strings.Contains(df, "COPY LICENSE NOTICE THIRD_PARTY.md IMAGE_NOTICE /usr/share/doc/graphlume/") {
		t.Error("the Dockerfile does not copy IMAGE_NOTICE into the image")
	}
	n := repoFile(t, "IMAGE_NOTICE")
	for _, want := range []string{"ca-certificates", "MPL-2.0", "sourcegraph/scip-java", "not part of this image"} {
		if !strings.Contains(n, want) {
			t.Errorf("IMAGE_NOTICE does not mention %q", want)
		}
	}
}

// The full image is a separate, glibc image: the binary, the full edition's
// toolchains where the binary looks for them, the Go standard library source
// go/types reads, and a notice for everything it adds. Dockerfile stays FROM
// scratch.
func TestFullImageShipsTheToolchainsAndItsNotice(t *testing.T) {
	parallelTest(t)
	if df := repoFile(t, "Dockerfile"); !strings.Contains(df, "\nFROM scratch\n") || strings.Contains(df, "bookworm") {
		t.Error("Dockerfile is no longer the FROM scratch image")
	}
	full := repoFile(t, "Dockerfile.full")
	for _, want := range []string{
		"\nFROM debian:bookworm-slim\n",
		`indexers bundle --platform "${TARGETOS}/${TARGETARCH}"`,
		"indexers stage --from /out/pack.tar.gz --into /out/toolchains",
		"COPY --from=build /out/graphlume /usr/local/bin/graphlume",
		"COPY --from=build /out/toolchains /usr/local/share/graphlume/toolchains",
		"COPY --from=build /usr/local/go/src /usr/local/go/src",
		"COPY --from=build /out/doc/licenses/NOTICE.txt /usr/share/doc/graphlume/TOOLCHAINS_NOTICE.txt",
		"COPY LICENSE NOTICE THIRD_PARTY.md IMAGE_FULL_NOTICE /usr/share/doc/graphlume/",
		"GOROOT=/usr/local/go",
		"USER 65532:65532",
	} {
		if !strings.Contains(full, want) {
			t.Errorf("Dockerfile.full lacks %q", want)
		}
	}
	n := repoFile(t, "IMAGE_FULL_NOTICE")
	for _, want := range []string{"debian:bookworm-slim", "TOOLCHAINS_NOTICE.txt", "/usr/share/doc/<package>/copyright",
		"GPL-2.0", "BSD-3-Clause", "sourcegraph/scip-java", "not part of this image"} {
		if !strings.Contains(n, want) {
			t.Errorf("IMAGE_FULL_NOTICE does not mention %q", want)
		}
	}
	if di := repoFile(t, ".dockerignore"); !strings.Contains(di, "\nDockerfile.full\n") {
		t.Error(".dockerignore does not keep Dockerfile.full out of the build context")
	}
}
