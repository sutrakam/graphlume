package pipeline

import (
	"context"
	"sort"
	"sync"
)

// SelectionTrace records which rule of the re-resolution selection
// (reresolve.go) chose each file. It is for the equivalence oracle and
// `doctor --engine`: nothing in the pipeline reads it, and a pass without one
// does exactly what it did before.
//
// Rule names: "pending", "backlog", "changed", "touching", "marker-subtree",
// "language-class", "group", "names", "return-types", "importers", "recovered", "ancestry",
// "converge-all", "comments" (rows moved by commentedit.go, not resolved again).
type SelectionTrace struct {
	mu     sync.Mutex
	byRule map[string]map[string]struct{}
}

type selectionTraceKey struct{}

// WithSelectionTrace returns ctx carrying t; an incremental pass run with it
// records into t.
func WithSelectionTrace(ctx context.Context, t *SelectionTrace) context.Context {
	return context.WithValue(ctx, selectionTraceKey{}, t)
}

func selectionTraceFrom(ctx context.Context) *SelectionTrace {
	t, _ := ctx.Value(selectionTraceKey{}).(*SelectionTrace)
	return t
}

func (t *SelectionTrace) note(rule string, paths ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.byRule == nil {
		t.byRule = map[string]map[string]struct{}{}
	}
	set := t.byRule[rule]
	if set == nil {
		set = map[string]struct{}{}
		t.byRule[rule] = set
	}
	for _, p := range paths {
		set[p] = struct{}{}
	}
}

// Rules returns, for each rule that selected anything, the files it chose,
// sorted.
func (t *SelectionTrace) Rules() map[string][]string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string][]string, len(t.byRule))
	for rule, set := range t.byRule {
		paths := make([]string, 0, len(set))
		for p := range set {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		out[rule] = paths
	}
	return out
}

// Selected returns every file any rule chose, sorted, whether it was resolved
// again or left as it was.
func (t *SelectionTrace) Selected() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	all := map[string]struct{}{}
	for _, set := range t.byRule {
		for p := range set {
			all[p] = struct{}{}
		}
	}
	out := make([]string, 0, len(all))
	for p := range all {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
