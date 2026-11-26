package patterns

import (
	"context"
	"testing"
)

func TestDeadCodeBitsetBFS(t *testing.T) {
	ctx := context.Background()

	symbols := []SymbolMeta{
		{ID: 1, Name: "main", FilePath: "cmd/main.go", IsRoot: true},
		{ID: 2, Name: "handleOrder", FilePath: "internal/order/handler.go", IsExported: false},
		{ID: 3, Name: "calculateTax", FilePath: "internal/tax/calculator.go", IsExported: false},
		{ID: 4, Name: "unusedLegacyHelper", FilePath: "internal/tax/legacy.go", IsExported: false, DocComment: "// Deprecated: use modern tax calculator instead."},
		{ID: 5, Name: "orphanInternalFunc", FilePath: "internal/util/orphan.go", IsExported: false},
	}

	// Call graph:
	// main (1) -> handleOrder (2) -> calculateTax (3)
	// 4 and 5 are unreachable
	edges := []CallEdge{
		{CallerID: 1, CalleeID: 2},
		{CallerID: 2, CalleeID: 3},
	}

	results := AnalyzeDeadCode(ctx, symbols, edges)
	if len(results) != len(symbols) {
		t.Fatalf("expected %d results, got %d", len(symbols), len(results))
	}

	resMap := make(map[int64]SymbolMeta, len(results))
	for _, r := range results {
		resMap[r.ID] = r
	}

	// 1, 2, 3 must be reachable
	if !resMap[1].IsReachable {
		t.Errorf("expected symbol 1 (main) to be reachable")
	}
	if !resMap[2].IsReachable {
		t.Errorf("expected symbol 2 (handleOrder) to be reachable")
	}
	if !resMap[3].IsReachable {
		t.Errorf("expected symbol 3 (calculateTax) to be reachable")
	}

	// 4 and 5 must be unreachable
	if resMap[4].IsReachable {
		t.Errorf("expected symbol 4 to be unreachable")
	}
	if !resMap[4].IsDeprecated {
		t.Errorf("expected symbol 4 to be marked deprecated")
	}

	if resMap[5].IsReachable {
		t.Errorf("expected symbol 5 (orphan) to be unreachable")
	}
	if resMap[5].IsDeprecated {
		t.Errorf("symbol 5 should not be deprecated")
	}
}
