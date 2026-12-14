package architecture

import (
	"os/exec"
	"strings"
	"testing"
)

// The man-page generator lives in its own main package (scripts/gen-man) so
// that cobra/doc and go-md2man are never linked into the binary users run,
// and THIRD_PARTY.md, which lists what the binary links, stays true.
func TestBinaryDoesNotLinkTheManPageGenerator(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "github.com/sutrakam/graphlume/cmd/graphlume").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}
	for _, dep := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		switch dep {
		case "github.com/spf13/cobra/doc", "github.com/cpuguy83/go-md2man/v2/md2man",
			"github.com/russross/blackfriday/v2", "github.com/sutrakam/graphlume/internal/manpages":
			t.Errorf("cmd/graphlume links %s; the man-page generator must stay in scripts/gen-man", dep)
		}
	}
}
