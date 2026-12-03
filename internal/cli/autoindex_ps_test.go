package cli

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
)

// TestAutoIndexIsListed: a background auto-index pass registers itself, so
// `graphlume ps` shows the process that is holding the index.
func TestAutoIndexIsListed(t *testing.T) {
	root := isolate(t)
	var seen []procreg.Entry
	autoIndexRegistered = func(e procreg.Entry) { seen = append(seen, e) }
	t.Cleanup(func() { autoIndexRegistered = nil })
	writeFiles(t, root, map[string]string{"a.go": "package p\n"})
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if out, err := run(t, root, "auto-index"); err != nil {
		t.Fatalf("auto-index: %v\n%s", err, out)
	}
	if len(seen) != 1 || seen[0].Command != "auto-index" {
		t.Errorf("registered %+v, want one auto-index entry", seen)
	}
}
