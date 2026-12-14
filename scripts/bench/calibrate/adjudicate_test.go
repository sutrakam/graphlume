package main

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/calibration"
	"github.com/sutrakam/graphlume/internal/registry"
)

func call(line int, fqn string) registry.HeuristicEdge {
	return registry.HeuristicEdge{File: "a.go", Line: line, Language: "go", Kind: "CALLS", Reason: "name match",
		Confidence: "high", DstName: "callee", DstFQN: fqn, DstFile: "a.go"}
}

func inst(line int) registry.HeuristicEdge {
	return registry.HeuristicEdge{File: "A.java", Line: line, Language: "java", Kind: "INSTANTIATES", Reason: "constructs",
		Confidence: "high", DstName: "Foo", DstFQN: "com.x.Foo", DstFile: "Foo.java"}
}

func TestAdjudicate(t *testing.T) {
	truth := []registry.TruthCallSite{
		{CallerFile: "a.go", CallerLine: 1, CalleeName: "callee", CalleeFQN: "pkg.B", CalleeFile: "a.go"},
		{CallerFile: "a.go", CallerLine: 2, CalleeName: "callee", CalleeFQN: "pkg.B", CalleeFile: "a.go"},
		{CallerFile: "a.go", CallerLine: 3, CalleeName: "other", CalleeFQN: "pkg.O", CalleeFile: "a.go"},
		{CallerFile: "A.java", CallerLine: 9, CalleeName: "Foo", CalleeFQN: "com.x.Foo", CalleeFile: "Foo.java"},      // the class itself
		{CallerFile: "A.java", CallerLine: 10, CalleeName: "Foo", CalleeFQN: "com.y.Foo", CalleeFile: "Foo.java"},     // same name, other class
		{CallerFile: "A.java", CallerLine: 11, CalleeName: "Foo", CalleeFQN: "com.x.Foo.Foo", CalleeFile: "Foo.java"}, // constructor symbol
		{CallerFile: "A.java", CallerLine: 12, CalleeName: "run", CalleeFQN: "com.x.Foo.run", CalleeFile: "Foo.java"}, // method of the class
		{CallerFile: "A.java", CallerLine: 13, CalleeName: "canon", CalleeFQN: "com.z.U.canon", CalleeFile: "U.java"}, // unrelated call
		{CallerFile: "A.java", CallerLine: 14, CalleeName: "<init>", CalleeFQN: "com.x.Foo.<init>", CalleeFile: "Foo.java"},
	}
	edges := []registry.HeuristicEdge{
		call(1, "pkg.B"), // same definition
		call(2, "pkg.C"), // same name, other definition
		call(3, "pkg.B"), // the compiler saw another name here
		call(4, "pkg.B"), // the compiler saw nothing here
		inst(9), inst(10), inst(11), inst(12), inst(13), inst(14),
		inst(15), // the compiler saw nothing here
	}
	want := []Verdict{Correct, Wrong, Unadjudicable, Unadjudicable,
		Correct, Wrong, Correct, Unadjudicable, Unadjudicable, Unadjudicable, Unadjudicable}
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

func TestSameTypeAcceptsEitherConstructorSide(t *testing.T) {
	cases := []struct {
		name, edge, callee string
		want               bool
	}{
		{"equal", "a/X.cs:X", "a/X.cs:X", true},
		{"edge names the constructor", "a/X.cs:X.X", "a/X.cs:X", true},
		{"compiler names the constructor", "a/X.cs:X", "a/X.cs:X.X", true},
		{"same name in another directory", "a/X.cs:X", "b/X.cs:X", false},
		{"another file of a partial or generic twin", "a/X.TResult.cs:X", "a/X.cs:X", false},
		{"different type", "a/X.cs:X", "a/X.cs:Y", false},
	}
	for _, c := range cases {
		if got := sameType(c.edge, c.callee, "X"); got != c.want {
			t.Errorf("%s: sameType(%q, %q) = %v, want %v", c.name, c.edge, c.callee, got, c.want)
		}
	}
}
