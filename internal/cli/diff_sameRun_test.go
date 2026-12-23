package cli

import (
	"strings"
	"testing"
)

// TestDiffFromTheCurrentRunNamesWhatToDefaultsTo: --from naming the current
// run, with --to left to its default, says the default is that same run
// instead of quoting an empty --to.
func TestDiffFromTheCurrentRunNamesWhatToDefaultsTo(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"go.mod":  "module example.com/m\n\ngo 1.22\n",
		"main.go": "package main\n\nfunc main() {}\n",
	})
	for _, c := range []string{"init", "index"} {
		if out, err := run(t, root, c); err != nil {
			t.Fatalf("%s: %v\n%s", c, err, out)
		}
	}
	_, err := run(t, root, "diff", "--from", "1")
	if err == nil || strings.Contains(err.Error(), `""`) || !strings.Contains(err.Error(), "current run") {
		t.Errorf("diff --from 1: %v", err)
	}
}
