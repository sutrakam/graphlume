package registry

import (
	"context"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// The constant-topic pass's reads and its edge replacement: the innermost
// function at a line, an event node by FQN, and a pass's edges made exactly
// the given set, an earlier one no longer made removed.
func TestConstantTopicPassHelpers(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	fid, _ := w.AddFile(ctx, &model.File{Path: "main.go", Language: "go", ContentHash: "h", ParseStatus: "ok"})
	sym := func(kind model.EntityKind, name, fqn string, from, to int) int64 {
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: kind, Name: name, FQN: fqn,
			Range:      model.Range{Start: model.Position{Line: from}, End: model.Position{Line: to}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	outer := sym(model.KindFunction, "outer", "main.go:outer", 1, 30)
	inner := sym(model.KindFunction, "inner", "main.go:inner", 5, 10)
	orders := sym(model.KindEvent, "orders", "event:kafka:orders", 7, 7)
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()

	if id, err := r.InnermostDefinitionAt(ctx, run.ID, "main.go", 7); err != nil || id != inner {
		t.Errorf("definition at 7 = %d, %v; want inner %d", id, err, inner)
	}
	if id, _ := r.InnermostDefinitionAt(ctx, run.ID, "main.go", 20); id != outer {
		t.Errorf("definition at 20 = %d, want outer %d", id, outer)
	}
	if id, _ := r.InnermostDefinitionAt(ctx, run.ID, "main.go", 40); id != 0 {
		t.Errorf("definition at 40 = %d, want none", id)
	}
	if id, _ := r.EventSymbolID(ctx, run.ID, "event:kafka:orders"); id != orders {
		t.Errorf("event = %d, want %d", id, orders)
	}
	if id, _ := r.EventSymbolID(ctx, run.ID, "event:kafka:missing"); id != 0 {
		t.Errorf("missing event = %d, want 0", id)
	}

	edge := func(src int64, line int) model.Edge {
		return model.Edge{SrcID: src, DstID: orders, Kind: model.EdgePublishes, Confidence: model.ConfidenceMedium,
			Evidence: model.Evidence{FilePath: "main.go", Range: model.Range{Start: model.Position{Line: line}},
				Source: model.SourceSourceCode, Detail: "pass: x"}}
	}
	if added, removed, err := r.ReplacePassEdges(ctx, run.ID, "event:kafka:", "pass: ", []model.Edge{edge(inner, 7), edge(outer, 20)}); err != nil || added != 2 || removed != 0 {
		t.Fatalf("first replace = %d added, %d removed, %v", added, removed, err)
	}
	if added, removed, err := r.ReplacePassEdges(ctx, run.ID, "event:kafka:", "pass: ", []model.Edge{edge(inner, 7)}); err != nil || added != 0 || removed != 1 {
		t.Fatalf("second replace = %d added, %d removed, %v; want the outer edge removed", added, removed, err)
	}
}
