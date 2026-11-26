package taint

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestTaintSQLiAndSanitizerAndRecursion(t *testing.T) {
	filePath := map[int64]string{1: "api/handler.go", 2: "db/repo.go"}
	symbols := []model.Symbol{
		{ID: 1, FileID: 1, Name: "OrderHandler", Range: model.Range{Start: model.Position{Line: 10}}},
		{ID: 2, FileID: 1, Name: "BuildQuery", Range: model.Range{Start: model.Position{Line: 25}}},
		{ID: 3, FileID: 2, Name: "ExecSQL", Range: model.Range{Start: model.Position{Line: 40}}},
		{ID: 4, FileID: 1, Name: "SafeHandler", Range: model.Range{Start: model.Position{Line: 50}}},
		{ID: 5, FileID: 1, Name: "SanitizeInput", Range: model.Range{Start: model.Position{Line: 60}}},
		// Recursive cycle to test guaranteed termination
		{ID: 6, FileID: 1, Name: "LoopA", Range: model.Range{Start: model.Position{Line: 70}}},
		{ID: 7, FileID: 1, Name: "LoopB", Range: model.Range{Start: model.Position{Line: 80}}},
	}
	edges := []model.Edge{
		{SrcID: 1, DstID: 2, Confidence: model.ConfidenceExact},
		{SrcID: 2, DstID: 3, Confidence: model.ConfidenceExact},
		{SrcID: 4, DstID: 5, Confidence: model.ConfidenceExact},
		{SrcID: 5, DstID: 3, Confidence: model.ConfidenceExact},
		{SrcID: 1, DstID: 6, Confidence: model.ConfidenceHigh},
		{SrcID: 6, DstID: 7, Confidence: model.ConfidenceHigh},
		{SrcID: 7, DstID: 6, Confidence: model.ConfidenceHigh},
	}

	rep := Analyze(context.Background(), symbols, edges, filePath, DefaultRules(), Options{
		MaxCallDepth:     8,
		MaxVisitedStates: 1000,
	})
	if len(rep.Findings) != 1 {
		t.Fatalf("expected exactly 1 finding (SanitizeInput must clear SafeHandler), got %d: %+v", len(rep.Findings), rep.Findings)
	}
	f := rep.Findings[0]
	if f.RuleID != "sql-injection" || f.Confidence != "exact" {
		t.Fatalf("unexpected finding: %+v", f)
	}
}
