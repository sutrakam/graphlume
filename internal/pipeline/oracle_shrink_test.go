package pipeline

import (
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/registry"
)

// ddmin returns a 1-minimal subset of items for which fails holds, by
// Zeller's delta debugging (complements only). fails(items) must be true.
func ddmin[T any](items []T, fails func([]T) bool) []T {
	n := 2
	for len(items) >= 2 {
		chunk := (len(items) + n - 1) / n
		reduced := false
		for start := 0; start < len(items); start += chunk {
			end := min(start+chunk, len(items))
			complement := append(append([]T{}, items[:start]...), items[end:]...)
			if len(complement) > 0 && fails(complement) {
				items, n, reduced = complement, max(n-1, 2), true
				break
			}
		}
		if !reduced {
			if n >= len(items) {
				break
			}
			n = min(n*2, len(items))
		}
	}
	return items
}

// stepOps is the per-path difference between two trees, as ops.
func stepOps(from, to map[string]string) []equivOp {
	var ops []equivOp
	for p := range from {
		if _, ok := to[p]; !ok {
			ops = append(ops, removeOp(p))
		}
	}
	for p, body := range to {
		if old, ok := from[p]; !ok || old != body {
			ops = append(ops, writeOp(p, body))
		}
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i].write+ops[i].remove < ops[j].write+ops[j].remove })
	return ops
}

// shrinkBudget is how long shrinkStep looks for a smaller diverging step. Each
// try indexes the tree four times, and on a repository of thousands of files
// an unbounded search ran into the test's own timeout, whose panic lost the
// report. Past it the smallest step found so far is the answer.
const shrinkBudget = 5 * time.Minute

// shrinkStep reduces a diverging step from→to to the fewest per-path changes
// that still diverge, by the same two-tier comparison replay runs, within
// shrinkBudget.
func shrinkStep(t *testing.T, from, to map[string]string) []equivOp {
	t.Helper()
	began := time.Now()
	fails := func(ops []equivOp) bool {
		if time.Since(began) > shrinkBudget {
			return false
		}
		after := applyOps(from, ops)
		return !quietEquivalent(t, from, after)
	}
	return ddmin(stepOps(from, to), fails)
}

// quietEquivalent compares one step on the plain tier, then on the typed one,
// without reporting.
func quietEquivalent(t *testing.T, from, to map[string]string) bool {
	t.Helper()
	return quietEquivalentOn(t, from, to, false) && quietEquivalentOn(t, from, to, true)
}

func quietEquivalentOn(t *testing.T, from, to map[string]string, withTypes bool) bool {
	t.Helper()
	inc := oracleFull(t, from, withTypes)
	inc.refreshTo(from, to, withTypes, nil)
	full := oracleFull(t, to, withTypes)
	core, _ := registry.OracleSectionNames()
	for _, s := range inc.oracle(registry.OracleOptions{}).Diff(full.oracle(registry.OracleOptions{})) {
		if slices.Contains(core, s) {
			return false
		}
	}
	return true
}

func TestDDMinFindsTheMinimalFailingSubset(t *testing.T) {
	items := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	got := ddmin(items, func(s []int) bool { return slices.Contains(s, 3) && slices.Contains(s, 7) })
	if !slices.Equal(got, []int{3, 7}) {
		t.Fatalf("ddmin = %v, want [3 7]", got)
	}
	if got := ddmin([]int{4}, func(s []int) bool { return len(s) > 0 }); !slices.Equal(got, []int{4}) {
		t.Fatalf("ddmin of one = %v", got)
	}
}
