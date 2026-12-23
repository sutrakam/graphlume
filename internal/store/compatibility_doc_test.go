package store

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestCompatibilityPageNamesTheLatestSchema: the page a person reads before
// going back to an older release must give the schema version this build writes.
func TestCompatibilityPageNamesTheLatestSchema(t *testing.T) {
	b, err := os.ReadFile("../../docs/compatibility.md")
	if err != nil {
		t.Fatal(err)
	}
	latest, err := LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	row := ""
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "| v1.") {
			row = l
		}
	}
	if want := fmt.Sprintf("| v%d |", latest); !strings.HasSuffix(row, want) {
		t.Errorf("the newest release's row in docs/compatibility.md is %q; it should end in %q", row, want)
	}
}
