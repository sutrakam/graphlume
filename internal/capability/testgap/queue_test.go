package testgap

import (
	"context"
	"reflect"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// queueFixture is a target with four untested callers that differ in exactly
// one ordering key each:
//
//	hub      2 exact callers of its own
//	traced   1 exact caller, and the trace data saw it
//	churned  1 exact caller, its file changes often
//	quietA   1 exact caller, at a lower path than quietB
//	quietB   1 exact caller
//
// A high (not exact) caller of hub must not count as proven.
func queueFixture(tb testing.TB) (capability.Deps, int64) {
	tb.Helper()
	return captest.Build(tb,
		[]captest.Sym{
			captest.S(1, "Target", "core/target.go").Export(),
			captest.S(2, "hub", "z/hub.go"),
			captest.S(3, "traced", "y/traced.go"),
			captest.S(4, "churned", "x/churned.go"),
			captest.S(5, "quietB", "w/quiet.go"),
			captest.S(6, "quietA", "v/quiet.go"),
			captest.S(10, "c1", "callers/c1.go"),
			captest.S(11, "c2", "callers/c2.go"),
			captest.S(12, "c3", "callers/c3.go"),
		},
		[]captest.Edge{
			captest.E(2, 1).WithConf(model.ConfidenceExact),
			captest.E(3, 1).WithConf(model.ConfidenceExact),
			captest.E(4, 1).WithConf(model.ConfidenceExact),
			captest.E(5, 1).WithConf(model.ConfidenceExact),
			captest.E(6, 1).WithConf(model.ConfidenceExact),
			captest.E(10, 2).WithConf(model.ConfidenceExact),
			captest.E(11, 2).WithConf(model.ConfidenceExact),
			captest.E(12, 2), // high: a lead, not a proof
			captest.E(10, 3).WithConf(model.ConfidenceExact),
			captest.E(10, 4).WithConf(model.ConfidenceExact),
			captest.E(10, 5).WithConf(model.ConfidenceExact),
			captest.E(10, 6).WithConf(model.ConfidenceExact),
		},
		realisticRefs)
}

func queueNames(q Queue) []string {
	out := make([]string, len(q.Entries))
	for i, e := range q.Entries {
		out[i] = e.Name
	}
	return out
}

func TestGapQueueOrdersByProvenCallersSpansChurnThenPosition(t *testing.T) {
	t.Parallel()
	deps, runID := queueFixture(t)
	ctx := context.Background()
	rep, err := AnalyzeWith(ctx, deps, runID, "Target", Options{})
	if err != nil {
		t.Fatal(err)
	}

	churn := map[string]int{"x/churned.go": 9, "y/traced.go": 1}
	spans := map[int64]int{3: 40}

	q, err := BuildQueue(ctx, deps, runID, rep, QueueSignals{Churn: churn, Spans: spans})
	if err != nil {
		t.Fatal(err)
	}
	// c1, c2 and c3 are reached at depth 2 and are untested too; they have
	// no callers, so they sort after every depth-1 gap, by path.
	want := []string{"hub", "traced", "churned", "quietA", "quietB", "c1", "c2", "c3"}
	if got := queueNames(q); !reflect.DeepEqual(got, want) {
		t.Fatalf("queue = %v, want %v", got, want)
	}
	if hub := q.Entries[0]; hub.ProvenCallers != 2 {
		t.Errorf("hub proven callers = %d, want 2 (the high caller is not proof)", hub.ProvenCallers)
	}
	if !q.TraceLoaded || !q.HistoryRead {
		t.Errorf("queue says trace loaded %t, history read %t; both were given", q.TraceLoaded, q.HistoryRead)
	}

	// Without trace data the span count is not a key at all: traced loses
	// its place to churned, which out-churns it.
	q, err = BuildQueue(ctx, deps, runID, rep, QueueSignals{Churn: churn})
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"hub", "churned", "traced", "quietA", "quietB", "c1", "c2", "c3"}
	if got := queueNames(q); !reflect.DeepEqual(got, want) {
		t.Fatalf("queue without traces = %v, want %v", got, want)
	}
	if q.TraceLoaded {
		t.Error("queue says trace data was loaded when none was given")
	}
	for _, e := range q.Entries {
		if e.Spans != nil {
			t.Errorf("%s carries a span count with no trace data loaded", e.Name)
		}
	}

	// Without history either, only callers and position order it.
	q, err = BuildQueue(ctx, deps, runID, rep, QueueSignals{})
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"hub", "quietA", "quietB", "churned", "traced", "c1", "c2", "c3"}
	if got := queueNames(q); !reflect.DeepEqual(got, want) {
		t.Fatalf("queue with no signals = %v, want %v", got, want)
	}
	if q.HistoryRead {
		t.Error("queue says history was read when none was given")
	}
}
