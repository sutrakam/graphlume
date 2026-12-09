package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// A file's rollback undoes the edge kind and source names it added to
// edge_kinds and edge_sources. The writer must forget them too: otherwise the
// next edge of that kind or source in the same batch is written without the
// name row and fails, latching the whole batch.
func TestWriterRollbackForgetsTheEdgeNamesItUndid(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	fid, err := w.AddFile(ctx, &model.File{Path: "a.go", Language: "go", ContentHash: "h", ParseStatus: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	sym := func(name string, line int) int64 {
		id, err := w.AddSymbol(ctx, &model.Symbol{
			FileID: fid, Kind: model.KindFunction, Name: name, FQN: "a." + name,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 1}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b := sym("A", 1), sym("B", 4)
	edge := func(line int) *model.Edge {
		return &model.Edge{SrcID: a, DstID: b, Kind: "NOT_SEEDED_KIND", Confidence: model.ConfidenceMedium,
			Evidence: model.Evidence{FilePath: "a.go", Range: model.Range{Start: model.Position{Line: line}},
				Source: "not_seeded_source"}}
	}

	if err := w.BeginFile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddEdge(ctx, edge(2)); err != nil {
		t.Fatal(err)
	}
	if err := w.RollbackFile(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.BeginFile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddEdge(ctx, edge(3)); err != nil {
		t.Fatalf("an edge whose kind a rolled-back file first named: %v", err)
	}
	if err := w.CommitFile(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM edges_v WHERE kind = 'NOT_SEEDED_KIND' AND source = 'not_seeded_source'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("%d edges of the new kind; want the one the second file wrote", n)
	}
}
