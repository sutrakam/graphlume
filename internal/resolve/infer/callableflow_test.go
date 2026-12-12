package infer

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func callableFlowFile() registry.FileRefs {
	return registry.FileRefs{
		FileID: 1, Path: "app/run.py", Language: "python",
		Refs: []registry.Reference{
			{ID: 1, FileID: 1, Name: "cb", Kind: "reference.call", ReceiverKind: model.ReceiverBare, Line: 2, Col: 5, ArgCount: 0},
		},
		Symbols: []registry.EnclosingSymbol{
			{ID: 10, Name: "run", StartLine: 1, EndLine: 2},
			{ID: 11, Name: "on_done", StartLine: 4, EndLine: 5},
		},
	}
}

// TestCallableFlowEdgesAreMedium: a function value that reaches a call made
// through a parameter gives a medium CALLS edge from the function making the
// call to the function reached; a site whose target is not a symbol of the
// file, or that repeats, gives nothing more.
func TestCallableFlowEdgesAreMedium(t *testing.T) {
	r := New(nil, Options{
		CallableFlow: func(fr registry.FileRefs) []CallableSite {
			return []CallableSite{
				{Line: 2, Target: "on_done", TargetLine: 4},
				{Line: 2, Target: "on_done", TargetLine: 4},
				{Line: 2, Target: "gone", TargetLine: 9},
			}
		},
	})
	edges, _, err := r.ResolveFile(context.Background(), callableFlowFile(), &Stats{})
	if err != nil {
		t.Fatal(err)
	}
	if len(edges) != 1 {
		t.Fatalf("want one edge, got %+v", edges)
	}
	e := edges[0]
	if e.SrcID != 10 || e.DstID != 11 || e.Kind != model.EdgeCalls || e.Confidence != model.ConfidenceMedium || e.Evidence.Range.Start.Line != 2 {
		t.Fatalf("edge %+v, want medium CALLS 10->11 at line 2", e)
	}
}

// TestCallableFlowOnlyOnUnboundCalls: a file whose calls the name-based pass
// bound is not analysed, and a site on a line with no unbound call is dropped.
func TestCallableFlowOnlyOnUnboundCalls(t *testing.T) {
	asked := false
	r := New(nil, Options{
		CallableFlow: func(fr registry.FileRefs) []CallableSite {
			asked = true
			return []CallableSite{{Line: 3, Target: "on_done", TargetLine: 4}}
		},
	})
	fr := callableFlowFile()
	fr.Refs = nil
	if edges, _, err := r.ResolveFile(context.Background(), fr, &Stats{}); err != nil || len(edges) != 0 || asked {
		t.Fatalf("no unbound call: want no analysis, got %+v, %v (asked=%v)", edges, err, asked)
	}
	edges, _, err := r.ResolveFile(context.Background(), callableFlowFile(), &Stats{})
	if err != nil {
		t.Fatal(err)
	}
	if !asked || len(edges) != 0 {
		t.Fatalf("site off the unbound line: want analysis and no edge, got %+v (asked=%v)", edges, asked)
	}
}

// TestCallableFlowRespectsMinConfidence: the edges are medium, so a resolver
// keeping only high bindings asks for none.
func TestCallableFlowRespectsMinConfidence(t *testing.T) {
	asked := false
	r := New(nil, Options{
		MinConfidence: model.ConfidenceHigh,
		CallableFlow: func(fr registry.FileRefs) []CallableSite {
			asked = true
			return []CallableSite{{Line: 2, Target: "on_done", TargetLine: 4}}
		},
	})
	edges, _, err := r.ResolveFile(context.Background(), callableFlowFile(), &Stats{})
	if err != nil {
		t.Fatal(err)
	}
	if asked || len(edges) != 0 {
		t.Fatalf("want no edge and no analysis under MinConfidence=high, got %+v (asked=%v)", edges, asked)
	}
}
