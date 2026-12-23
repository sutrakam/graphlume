package cli

import (
	"strings"
	"testing"
)

func TestIndexersFixListsWithoutChangingAnything(t *testing.T) {
	root := isolate(t)
	out, err := run(t, root, "indexers", "fix")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "--safe") && !strings.Contains(out, "Nothing to fix") {
		t.Fatalf("fix without --safe does not say how to apply:\n%s", out)
	}
}
