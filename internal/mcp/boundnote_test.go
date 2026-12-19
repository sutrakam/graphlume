package mcp

import (
	"strings"
	"testing"
)

// A call bound on the member name alone that the compiler then proved is not
// described as the row most likely to be wrong (E2E D12).
func TestBoundNoteDoesNotDoubtCallsTheCompilerProved(t *testing.T) {
	parallelTest(t)
	set := boundSiteSet{
		name: "Detect", counts: map[string]int{"d": 2, anExpression: 1},
		onValue: 3, onValueAt: []string{"a.go:1", "a.go:2", "b.go:3"},
	}
	const doubt = "most likely to be a call to something else"
	all := map[string]bool{"a.go:1": true, "a.go:2": true, "b.go:3": true}
	if n := set.note("Detect", all); strings.Contains(n, doubt) || !strings.Contains(n, "the compiler proved each of them") {
		t.Errorf("all proven: %s", n)
	}
	some := map[string]bool{"a.go:1": true}
	if n := set.note("Detect", some); !strings.Contains(n, "2 of them were made on a value") || !strings.Contains(n, "1 more made that way were proven") {
		t.Errorf("one proven: %s", n)
	}
	if n := set.note("Detect", nil); !strings.Contains(n, "3 of them") || !strings.Contains(n, doubt) {
		t.Errorf("none proven: %s", n)
	}
}
