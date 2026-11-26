package check

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

type fakeFanoutReg struct {
	Registry
	files   []model.File
	symbols []model.Symbol
	edges   []model.Edge
}

func (f fakeFanoutReg) Files(context.Context, int64) ([]model.File, error)     { return f.files, nil }
func (f fakeFanoutReg) Symbols(context.Context, int64) ([]model.Symbol, error) { return f.symbols, nil }
func (f fakeFanoutReg) Edges(context.Context, int64) ([]model.Edge, error)     { return f.edges, nil }

func fanoutReg() fakeFanoutReg {
	return fakeFanoutReg{
		files: []model.File{
			{ID: 1, Path: "internal/service/order.go"},
			{ID: 2, Path: "internal/servicekit/kit.go"},
		},
		symbols: []model.Symbol{
			{ID: 10, FileID: 1, Name: "GodService", Range: model.Range{Start: model.Position{Line: 12}}},
			{ID: 11, FileID: 1, Name: "A"},
			{ID: 12, FileID: 1, Name: "B"},
			{ID: 13, FileID: 1, Name: "C"},
			{ID: 14, FileID: 1, Name: "D"},
			{ID: 20, FileID: 2, Name: "KitGod", Range: model.Range{Start: model.Position{Line: 3}}},
		},
		edges: []model.Edge{
			{SrcID: 10, DstID: 11, Kind: model.EdgeCalls, Confidence: model.ConfidenceExact},
			{SrcID: 10, DstID: 12, Kind: model.EdgeReferences, Confidence: model.ConfidenceHigh},
			{SrcID: 10, DstID: 13, Kind: model.EdgeInstantiates, Confidence: model.ConfidenceMedium},
			// Not a dependency: containment never counts.
			{SrcID: 10, DstID: 14, Kind: model.EdgeContains, Confidence: model.ConfidenceExact},
			{SrcID: 20, DstID: 11, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh},
			{SrcID: 20, DstID: 12, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh},
			{SrcID: 20, DstID: 13, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh},
		},
	}
}

// Only dependency edges count, and a directory scope matches whole path
// segments: internal/service does not cover internal/servicekit.
func TestMaxOutDegreeCountsDependenciesInScope(t *testing.T) {
	for _, scope := range []string{"internal/service", "internal/service/", "internal/service/**"} {
		res, err := Evaluate(context.Background(), Env{
			Policy: policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Scope: scope, Limit: 2, Severity: policy.SeverityWarning}},
			Reg:    fanoutReg(), RunID: 1,
		})
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if len(res.Violations) != 1 {
			t.Fatalf("scope %q: want 1 violation, got %+v", scope, res.Violations)
		}
		v := res.Violations[0]
		if v.Path != "internal/service/order.go" || v.Line != 12 || v.RuleID != "graphlume.policy.max-out-degree" ||
			v.Message != "GodService has 3 outgoing dependencies (limit 2)" {
			t.Fatalf("scope %q: %+v", scope, v)
		}
	}
	// Containment would have made it 4; with limit 3 nothing fires.
	res, err := Evaluate(context.Background(), Env{
		Policy: policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Scope: "internal/service", Limit: 3}},
		Reg:    fanoutReg(), RunID: 1,
	})
	if err != nil || len(res.Violations) != 0 {
		t.Fatalf("CONTAINS was counted: %+v, %v", res.Violations, err)
	}
}

func TestMaxOutDegreeIsConfigured(t *testing.T) {
	p := policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Limit: 1}}
	if got := p.Configured(); len(got) != 1 || got[0] != policy.RuleMaxOutDegree {
		t.Fatalf("Configured() = %v", got)
	}
	if policy.RuleID(policy.RuleMaxOutDegree) == "" {
		t.Fatal("max_out_degree has no SARIF rule id")
	}
}
