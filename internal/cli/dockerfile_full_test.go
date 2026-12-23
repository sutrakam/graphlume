package cli

import (
	"strings"
	"testing"
)

// M6: the full image builds for linux/amd64 and linux/arm64, and scip-ruby
// (like scip-clang) has a pinned release for linux/amd64 only, so the image
// may not promise Ruby without saying where. The target platform arguments
// have defaults for a builder that does not set them.
func TestFullImageSaysWhereRubyIsProven(t *testing.T) {
	parallelTest(t)
	full := repoFile(t, "Dockerfile.full")
	for _, want := range []string{"ARG TARGETOS=linux\n", "ARG TARGETARCH=amd64\n"} {
		if !strings.Contains(full, want) {
			t.Errorf("Dockerfile.full lacks %q", want)
		}
	}
	for i, line := range strings.Split(full, "\n") {
		if strings.Contains(line, "Ruby") && !strings.Contains(line, "linux/amd64") {
			t.Errorf("line %d promises Ruby without naming linux/amd64: %s", i+1, line)
		}
	}
}
