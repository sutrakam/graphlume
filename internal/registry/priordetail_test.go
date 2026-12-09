package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestRetractionRestoresTheResolversReason: an edge the compiler upgraded and
// then stopped proving goes back to the resolver's claim, reason included.
func TestRetractionRestoresTheResolversReason(t *testing.T) {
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
	f := model.File{Path: "a.go", Language: "go", ContentHash: "h", ParseStatus: "ok"}
	fid, err := w.AddFile(ctx, &f)
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name string, line int) int64 {
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: "a." + name,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 1}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b := mk("A", 1), mk("B", 5)
	ev := model.Evidence{FilePath: "a.go", Range: model.Range{Start: model.Position{Line: 2}}, Source: model.SourceInferred,
		Detail: "defined in the same file"}
	if _, err := w.AddEdge(ctx, &model.Edge{SrcID: a, DstID: b, Kind: model.EdgeCalls, Confidence: model.ConfidenceMedium, Evidence: ev}); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()

	up := ev
	up.Source, up.Detail = model.SourceCompiler, "scip: test"
	if _, err := r.UpgradeEdges(ctx, run.ID, []model.Edge{{SrcID: a, DstID: b, Kind: model.EdgeCalls, Confidence: model.ConfidenceExact, Evidence: up}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RetractStaleNoting(ctx, run.ID, "scip: test", map[EdgeKey]struct{}{}, nil); err != nil {
		t.Fatal(err)
	}
	var conf, detail, prior string
	if err := db.QueryRowContext(ctx, `SELECT confidence, detail, prior_detail FROM edges_v WHERE src_id = ? AND dst_id = ?`, a, b).
		Scan(&conf, &detail, &prior); err != nil {
		t.Fatal(err)
	}
	if conf != "medium" || detail != "defined in the same file" || prior != "" {
		t.Fatalf("after retraction: confidence %q detail %q prior_detail %q; want medium, the resolver's reason, and an empty prior", conf, detail, prior)
	}
}

// TestScopedRetractionLeavesOtherFilesAlone: with a file limit, a compiler
// edge evidenced outside it is not withdrawn, because a pass over some files
// cannot speak for the others.
func TestScopedRetractionLeavesOtherFilesAlone(t *testing.T) {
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
	ids := map[string]int64{}
	for _, path := range []string{"a.go", "b.go"} {
		f := model.File{Path: path, Language: "go", ContentHash: "h" + path, ParseStatus: "ok"}
		fid, err := w.AddFile(ctx, &f)
		if err != nil {
			t.Fatal(err)
		}
		for i, name := range []string{"X", "Y"} {
			id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: path + "." + name,
				Range:      model.Range{Start: model.Position{Line: 1 + 4*i}, End: model.Position{Line: 2 + 4*i}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
			if err != nil {
				t.Fatal(err)
			}
			ids[path+name] = id
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	var edges []model.Edge
	for _, path := range []string{"a.go", "b.go"} {
		edges = append(edges, model.Edge{SrcID: ids[path+"X"], DstID: ids[path+"Y"], Kind: model.EdgeCalls, Confidence: model.ConfidenceExact,
			Evidence: model.Evidence{FilePath: path, Range: model.Range{Start: model.Position{Line: 2}}, Source: model.SourceCompiler, Detail: "scip: test"}})
	}
	if _, err := r.UpgradeEdges(ctx, run.ID, edges); err != nil {
		t.Fatal(err)
	}
	st, err := r.RetractStaleIn(ctx, run.ID, "scip: test", map[EdgeKey]struct{}{}, map[string]struct{}{"a.go": {}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.Deleted != 1 {
		t.Errorf("deleted %d edges, want 1 (the one evidenced in a.go)", st.Deleted)
	}
	var left []string
	rows, err := db.QueryContext(ctx, `SELECT evidence_file FROM edges_v WHERE index_run_id = ?`, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			t.Fatal(err)
		}
		left = append(left, f)
	}
	if len(left) != 1 || left[0] != "b.go" {
		t.Errorf("edges left %v, want only b.go's", left)
	}
}
