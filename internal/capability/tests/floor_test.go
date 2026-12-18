package tests

import (
	"context"
	"testing"

	"github.com/sutrakam/graphlume/internal/capability/captest"
	"github.com/sutrakam/graphlume/internal/engine"
	"github.com/sutrakam/graphlume/pkg/model"
)

func TestTestsFloorIsMediumByDefault(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	if got := (Options{}).withDefaults().MinConfidence; got != model.ConfidenceMedium {
		t.Fatalf("default MinConfidence = %q, want medium", got)
	}
	if got := (Options{MinConfidence: model.ConfidenceLow}).withDefaults().MinConfidence; got != model.ConfidenceLow {
		t.Fatalf("an explicit low was overridden: %q", got)
	}
	engine.SetEdgeCorrectness(false)
	if got := (Options{}).withDefaults().MinConfidence; got != "" {
		t.Fatalf("switch off: default MinConfidence = %q, want unset", got)
	}
}

// A test whose only call path to the target crosses a low-confidence edge is
// listed with that confidence and is not counted as proven, with
// engine.edge_correctness off (the default) as with it on. Before the floor
// it was the report's one "proven by graph" test.
func TestLowPathIsListedButNotProven(t *testing.T) {
	for _, on := range []bool{false, true} {
		restore := engine.SwapEdgeCorrectness(on)
		// TestGuess --low--> target; TestReal --high--> helper --medium--> target
		deps, runID := captest.Build(t,
			[]captest.Sym{
				captest.S(1, "target", "svc/a.go"),
				captest.S(2, "TestGuess", "other/guess_test.go"),
				captest.S(3, "helper", "svc/c.go"),
				captest.S(4, "TestReal", "other/real_test.go"),
			},
			[]captest.Edge{
				captest.E(2, 1).WithConf(model.ConfidenceLow),
				captest.E(3, 1).WithConf(model.ConfidenceMedium),
				captest.E(4, 3).WithConf(model.ConfidenceHigh),
			}, captest.Refs{Resolved: 80, Ambiguous: 5, Unresolved: 12, Pending: 3})
		rep, err := FindTestsWith(context.Background(), deps, runID, "target", Options{MinConfidence: model.ConfidenceLow})
		restore()
		if err != nil {
			t.Fatalf("edge_correctness=%v: %v", on, err)
		}
		byName := map[string]TestHit{}
		for _, h := range rep.Tests {
			byName[h.Name] = h
		}
		guess, real := byName["TestGuess"], byName["TestReal"]
		if guess.Name == "" || guess.Confidence != model.ConfidenceLow || guess.Proven() || !guess.WeakOnly() {
			t.Errorf("edge_correctness=%v: TestGuess = %+v, want listed at low, not proven, weak only", on, guess)
		}
		if !real.Proven() || real.WeakOnly() || real.Confidence != model.ConfidenceMedium {
			t.Errorf("edge_correctness=%v: TestReal = %+v, want proven at medium", on, real)
		}
		if rep.ProvenByGraph != 1 || rep.WeakOnly != 1 {
			t.Errorf("edge_correctness=%v: proven %d weak-only %d, want 1 and 1", on, rep.ProvenByGraph, rep.WeakOnly)
		}
	}
}

// With nothing but low links, the report has candidates and no proof: zero
// proven, every test weak-only, and the gap suggestion that says so.
func TestOnlyLowLinksProveNothing(t *testing.T) {
	deps, runID := captest.Build(t,
		[]captest.Sym{
			captest.S(1, "target", "svc/a.go").Export(),
			captest.S(2, "TestGuess", "other/guess_test.go"),
		},
		[]captest.Edge{captest.E(2, 1).WithConf(model.ConfidenceLow)},
		captest.Refs{Resolved: 80, Ambiguous: 5, Unresolved: 12, Pending: 3})
	rep, err := FindTestsWith(context.Background(), deps, runID, "target", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Tests) != 1 || rep.ProvenByGraph != 0 || rep.WeakOnly != 1 {
		t.Fatalf("tests %d proven %d weak-only %d, want 1, 0, 1", len(rep.Tests), rep.ProvenByGraph, rep.WeakOnly)
	}
	found := false
	for _, s := range SuggestMissingScenarios(rep.Target, rep) {
		if s.Kind == GapNoProvenExecution {
			found = true
		}
	}
	if !found {
		t.Fatal("a report with no proven test must suggest confirming one runs the target")
	}
}
