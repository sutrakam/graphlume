package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestSymbolDocReadsOneDoc: SymbolDoc returns the doc Symbols lists for that
// id, and "" without an error for an id the index does not hold.
func TestSymbolDocReadsOneDoc(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "b.go", Language: "go", ContentHash: "h2", ParseStatus: "ok"}
	syms := []model.Symbol{{Kind: model.KindFunction, Name: "G", FQN: "b.G", Doc: "G does it.",
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}}
	if err := r.ReplaceFile(ctx, run.ID, &f, syms, nil, AllowCommittedRun()); err != nil {
		t.Fatal(err)
	}
	all, err := r.Symbols(ctx, run.ID)
	if err != nil || len(all) != 1 {
		t.Fatalf("symbols = %v, %v", all, err)
	}
	if doc, err := r.SymbolDoc(ctx, all[0].ID); err != nil || doc != all[0].Doc || doc == "" {
		t.Fatalf("SymbolDoc = %q, %v; Symbols has %q", doc, err, all[0].Doc)
	}
	if doc, err := r.SymbolDoc(ctx, all[0].ID+1000); err != nil || doc != "" {
		t.Fatalf("missing symbol: %q, %v", doc, err)
	}
}
