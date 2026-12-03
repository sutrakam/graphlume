package cli

import (
	"strings"
	"testing"
)

// Every archive carries the licence inventory beside LICENSE and NOTICE, and
// the release job runs the gate before it builds and against what it built.
func TestReleaseShipsAndGatesTheLicenceInventory(t *testing.T) {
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
