package main

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/calibration"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

func call(line int, fqn string) registry.HeuristicEdge {
	return registry.HeuristicEdge{File: "a.go", Line: line, Language: "go", Kind: "CALLS", Reason: "name match",
		Confidence: "high", DstName: "callee", DstFQN: fqn, DstFile: "a.go"}
}

func TestAdjudicate(t *testing.T) {
	truth := []registry.TruthCallSite{
		{CallerFile: "a.go", CallerLine: 1, CalleeName: "callee", CalleeFQN: "pkg.B", CalleeFile: "a.go"},
		{CallerFile: "a.go", CallerLine: 2, CalleeName: "callee", CalleeFQN: "pkg.B", CalleeFile: "a.go"},
		{CallerFile: "a.go", CallerLine: 3, CalleeName: "other", CalleeFQN: "pkg.O", CalleeFile: "a.go"},
		{CallerFile: "A.java", CallerLine: 9, CalleeName: "<init>", CalleeFQN: "com.x.Foo.<init>", CalleeFile: "Foo.java"},
		{CallerFile: "A.java", CallerLine: 10, CalleeName: "<init>", CalleeFQN: "com.x.Bar.<init>", CalleeFile: "Foo.java"},
	}
	edges := []registry.HeuristicEdge{
		call(1, "pkg.B"), // same definition
		call(2, "pkg.C"), // same name, other definition
		call(3, "pkg.B"), // the compiler saw another name here
		call(4, "pkg.B"), // the compiler saw nothing here
		{File: "A.java", Line: 9, Kind: "INSTANTIATES", DstName: "Foo", DstFQN: "com.x.Foo", DstFile: "Foo.java"},
		{File: "A.java", Line: 10, Kind: "INSTANTIATES", DstName: "Foo", DstFQN: "com.x.Foo", DstFile: "Foo.java"},
	}
	want := []Verdict{Correct, Wrong, Unadjudicable, Unadjudicable, Correct, Wrong}
	got := Adjudicate(edges, truth)
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("edge %d (%s:%d): %v, want %v", i, edges[i].File, edges[i].Line, got[i], want[i])
		}
	}
}

func TestCellsGroupByRepositoryAndObservedTier(t *testing.T) {
	low := call(5, "pkg.B")
	low.Confidence = "low"
	ev := []RepoEvidence{
		{Repo: "r2", Edges: []registry.HeuristicEdge{call(1, "pkg.B"), call(2, "pkg.C")}, Verdicts: []Verdict{Correct, Wrong}},
		{Repo: "r1", Edges: []registry.HeuristicEdge{call(1, "pkg.B"), low}, Verdicts: []Verdict{Correct, Unadjudicable}},
	}
	cells := Cells(ev, map[string]bool{"go": true})
	if len(cells) != 1 {
		t.Fatalf("%+v", cells)
	}
	c := cells[0]
	if c.Language != "go" || c.Reason != "name match" || !c.Oracle || c.Observed != calibration.TierHigh {
		t.Fatalf("cell = %+v", c)
	}
	if len(c.Repos) != 2 || c.Repos[0] != (calibration.RepoCount{Repo: "r1", Correct: 1, Unadjudicable: 1}) ||
		c.Repos[1] != (calibration.RepoCount{Repo: "r2", Correct: 1, Wrong: 1}) {
		t.Fatalf("repos = %+v", c.Repos)
	}
}
