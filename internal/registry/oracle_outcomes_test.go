package registry

import (
	"context"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func outcomeRun(t *testing.T, r *Registry, targetLine int) (int64, map[string]int64) {
	t.Helper()
	files := []fileSpec{
		{path: "a.go", lang: "go", hash: "ha", syms: []symSpec{{fqn: "a.go#A", name: "A", line: 3, kind: model.KindFunction}}},
		{path: "b.go", lang: "go", hash: "hb", syms: []symSpec{{fqn: "b.go#B", name: "B", line: targetLine, kind: model.KindFunction}}},
		{path: "c.go", lang: "go", hash: "hc", syms: []symSpec{{fqn: "c.go#C", name: "C", line: 1, kind: model.KindFunction}}},
	}
	run, err := r.BeginRun(context.Background(), "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	ids := writeContent(t, r, run.ID, files, nil)
	return run.ID, ids
}

func outcomes(t *testing.T, r *Registry, run int64) map[string]string {
	t.Helper()
	m, err := r.ReferenceOutcomesByFile(context.Background(), run)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestReferenceOutcomesIgnoreATargetsLine: a body edit above B moves B down.
// The caller's outcome is unchanged (correction C5), so a.go is not Changed.
func TestReferenceOutcomesIgnoreATargetsLine(t *testing.T) {
	r, _ := newTestRegistry(t)
	a, ia := outcomeRun(t, r, 5)
	addRef(t, r, a, "a.go", "B", 4, "resolved", ia["b.go#B"])
	b, ib := outcomeRun(t, r, 9)
	addRef(t, r, b, "a.go", "B", 4, "resolved", ib["b.go#B"])
	if got := ChangedReferenceFiles(outcomes(t, r, a), outcomes(t, r, b)); len(got) != 0 {
		t.Fatalf("changed = %v, want none: only the target's line moved", got)
	}
}

func TestChangedReferenceFilesNamesTheFileWhoseOutcomeMoved(t *testing.T) {
	r, _ := newTestRegistry(t)
	a, ia := outcomeRun(t, r, 5)
	addRef(t, r, a, "a.go", "B", 4, "resolved", ia["b.go#B"])
	addRef(t, r, a, "c.go", "X", 2, "unresolved", 0)
	b, ib := outcomeRun(t, r, 5)
	addRef(t, r, b, "a.go", "B", 4, "unresolved", 0)
	addRef(t, r, b, "c.go", "X", 2, "unresolved", 0)
	_ = ib
	got := ChangedReferenceFiles(outcomes(t, r, a), outcomes(t, r, b))
	if !slices.Equal(got, []string{"a.go"}) {
		t.Fatalf("changed = %v, want [a.go]", got)
	}
	// Every file of the run has an entry, with or without references.
	if m := outcomes(t, r, b); len(m) != 3 {
		t.Fatalf("outcomes cover %d files, want 3", len(m))
	}
}

func TestChangedReferenceFilesCountsAddedFilesAndIgnoresDeletedOnes(t *testing.T) {
	before := map[string]string{"a.go": "x", "gone.go": "y"}
	after := map[string]string{"a.go": "x", "new.go": "z"}
	if got := ChangedReferenceFiles(before, after); !slices.Equal(got, []string{"new.go"}) {
		t.Fatalf("changed = %v, want [new.go]", got)
	}
}
