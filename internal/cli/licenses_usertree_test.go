package cli

import (
	"strings"
	"testing"
)

// TestLicensesInventoryOutsideGraphLumeSourceSaysWhatItIsFor: in a user's Go
// module, plain licenses (and --check, --gate) is refused with a message
// saying it builds GraphLume's own THIRD_PARTY.md and naming --json, not
// relayed from go list.
func TestLicensesInventoryOutsideGraphLumeSourceSaysWhatItIsFor(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"go.mod":  "module example.com/user\n\ngo 1.22\n",
		"main.go": "package main\n\nfunc main() {}\n",
	})
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	for _, args := range [][]string{{"licenses"}, {"licenses", "--check"}, {"licenses", "--gate"}} {
		_, err := run(t, root, args...)
		if err == nil || !strings.Contains(err.Error(), "GraphLume source tree") ||
			!strings.Contains(err.Error(), "licenses --json") || strings.Contains(err.Error(), "go list") {
			t.Errorf("%v in a user module: %v", args, err)
		}
	}
}
