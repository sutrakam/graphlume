package cli

import (
	"slices"
	"strings"
	"testing"
)

// The macOS, Linux and FreeBSD archives pack man/, generated in the release
// job by scripts/gen-man, beside LICENSE and THIRD_PARTY.md.
func TestUnixArchivesShipManPages(t *testing.T) {
	parallelTest(t)
	for _, a := range workflowArchives(t) {
		if strings.Contains(a.name, "windows") {
			continue
		}
		if !slices.Contains(a.members, "man") {
			t.Errorf("%s does not pack man: %v", a.name, a.members)
		}
	}
	wf := repoFile(t, buildWorkflow)
	if !strings.Contains(wf, "go run ./scripts/gen-man -out dist/man") {
		t.Error("build-release.yml does not generate the man pages")
	}
	if n := strings.Count(wf, "cp -R dist/man "); n != 11 {
		t.Errorf("build-release.yml copies man/ into %d archive directories, want the 11 macOS, Linux and FreeBSD ones", n)
	}
	if !strings.Contains(wf, `zip -qry "../graphlume-mac.zip" graphlume gl LICENSE NOTICE README.md THIRD_PARTY.md man)`) {
		t.Error("graphlume-mac.zip does not pack man")
	}
}
