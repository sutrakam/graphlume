package check

import (
	"context"
	"encoding/json"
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

func TestMaxOutDegreeAndSARIF(t *testing.T) {
	reg := fakeFanoutReg{
		files: []model.File{{ID: 1, Path: "internal/service/order.go"}},
		symbols: []model.Symbol{
			{ID: 10, FileID: 1, Name: "GodService", Range: model.Range{Start: model.Position{Line: 12}}},
			{ID: 11, FileID: 1, Name: "A"},
			{ID: 12, FileID: 1, Name: "B"},
			{ID: 13, FileID: 1, Name: "C"},
		},
		edges: []model.Edge{
			{SrcID: 10, DstID: 11, Confidence: model.ConfidenceExact},
			{SrcID: 10, DstID: 12, Confidence: model.ConfidenceHigh},
			{SrcID: 10, DstID: 13, Confidence: model.ConfidenceMedium},
		},
	}

	res, err := Evaluate(context.Background(), Env{
		Policy: policy.Policy{
			MaxOutDegree: &policy.MaxOutDegree{
				Scope:    "internal/service/**",
				Limit:    2,
				Severity: policy.SeverityWarning,
			},
		},
		Reg:   reg,
		RunID: 1,
	})
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if len(res.Violations) != 1 || res.Violations[0].Path != "internal/service/order.go" {
		t.Fatalf("expected 1 violation for GodService, got %+v", res.Violations)
	}

	sarifBytes, err := res.SARIF()
	if err != nil {
		t.Fatalf("SARIF: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(sarifBytes, &doc); err != nil {
		t.Fatalf("invalid SARIF JSON: %v", err)
	}
	if doc["version"] != "2.1.0" {
		t.Fatalf("unexpected SARIF version: %v", doc["version"])
	}
}
