package cli

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/resolve/infer"
)

// TestTruncationNote: a pass that cut a name's definitions says so, and a pass
// that cut none says nothing.
func TestTruncationNote(t *testing.T) {
	if got := truncationNote(infer.Stats{}); got != "" {
		t.Errorf("no name cut, note = %q", got)
	}
	got := truncationNote(infer.Stats{TruncatedNames: 2, CapTruncated: 5})
	for _, want := range []string{"2 names have more than 1,000 definitions", "5 references were decided from a cut list and not kept"} {
		if !strings.Contains(got, want) {
			t.Errorf("note %q lacks %q", got, want)
		}
	}
}
