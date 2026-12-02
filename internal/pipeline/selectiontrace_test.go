package pipeline

import (
	"context"
	"slices"
	"testing"
)

// TestSelectionTraceAccountsForEveryReResolvedFile: the trace's union is the
// pass's re-resolved set, and the rules say why each file is in it.
func TestSelectionTraceAccountsForEveryReResolvedFile(t *testing.T) {
	h := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() { B() }\n",
		"b.go": "package p\n\nfunc B() {}\n",
		"c.go": "package p\n\nfunc C() { B() }\n",
		"d.go": "package p\n\nfunc D() {}\n",
	})
	h.resolveAll()
	// A signature change: rule 3 selects every file naming B.
	h.write("b.go", "package p\n\nfunc B(x int) {}\n")

	ctx := context.Background()
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		t.Fatal(err)
	}
	tr := &SelectionTrace{}
	stats, err := Incremental(WithSelectionTrace(ctx, tr), h.reg, h.runID, h.walker, changes, IncrementalOptions{Resolve: true})
	if err != nil {
		t.Fatal(err)
	}
	sel := tr.Selected()
	if int64(len(sel)) != stats.ReResolved {
		t.Fatalf("trace holds %d files %v, the pass re-resolved %d", len(sel), sel, stats.ReResolved)
	}
	rules := tr.Rules()
	if !slices.Contains(rules["changed"], "b.go") {
		t.Errorf("rule changed = %v, want b.go in it (all rules: %v)", rules["changed"], rules)
	}
	for _, p := range []string{"a.go", "c.go"} {
		if !slices.Contains(sel, p) {
			t.Errorf("%s calls B, whose signature changed, but was not selected (rules: %v)", p, rules)
		}
	}
}

// TestSelectionTraceIsOptional: without a trace the pass runs as before.
func TestSelectionTraceIsOptional(t *testing.T) {
	h := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() { B() }\n",
		"b.go": "package p\n\nfunc B() {}\n",
	})
	h.resolveAll()
	h.write("b.go", "package p\n\nfunc B(x int) {}\n")
	if stats := h.syncResolving(); stats.ReResolved == 0 {
		t.Fatal("nothing re-resolved")
	}
}
