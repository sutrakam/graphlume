package registry

import (
	"context"
	"fmt"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The integer read returns every dependency edge with its ends' files and the
// source's line; paths and names come from their own reads.
func TestDependencyEdgeRefsAndTheirNames(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	fa, err := w.AddFile(ctx, &model.File{Path: "a/x.go", Language: "go", ContentHash: "a"})
	if err != nil {
		t.Fatal(err)
	}
	fb, err := w.AddFile(ctx, &model.File{Path: "b/y.go", Language: "go", ContentHash: "b"})
	if err != nil {
		t.Fatal(err)
	}
	sym := func(fid int64, name string, line int) int64 {
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: name,
			Range: model.Range{Start: model.Position{Line: line}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b := sym(fa, "A", 4), sym(fb, "B", 9)
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.AddResolvedEdges(ctx, run.ID, []model.Edge{
		{SrcID: a, DstID: b, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: "a/x.go", Range: model.Range{Start: model.Position{Line: 5}}, Source: model.SourceSourceCode}},
		{SrcID: b, DstID: a, Kind: model.EdgeReads, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{Source: model.SourceSourceCode}},
	}); err != nil {
		t.Fatal(err)
	}

	refs, err := reg.DependencyEdgeRefs(ctx, run.ID, []string{"CALLS"})
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 {
		t.Fatalf("refs: %+v", refs)
	}
	r := refs[0]
	if r.SrcID != a || r.DstID != b || r.Kind != model.EdgeCalls || r.SrcFileID != fa || r.DstFileID != fb ||
		r.SrcLine != 4 || r.SrcTopLevel || r.EvidenceFile != "a/x.go" || r.EvidenceLine != 5 {
		t.Errorf("ref: %+v", r)
	}
	paths, err := reg.FilePaths(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if paths[fa] != "a/x.go" || paths[fb] != "b/y.go" {
		t.Errorf("paths: %v", paths)
	}
	names, err := reg.SymbolNames(ctx, []int64{a, b, a})
	if err != nil {
		t.Fatal(err)
	}
	if names[a] != "A" || names[b] != "B" || len(names) != 2 {
		t.Errorf("names: %v", names)
	}
}

// SymbolNames reads more ids than one SQLite statement takes in batches, and
// returns every one of them.
func TestSymbolNamesReadsEveryBatch(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	fid, err := w.AddFile(ctx, &model.File{Path: "a/x.go", Language: "go", ContentHash: "a"})
	if err != nil {
		t.Fatal(err)
	}
	const n = 1200 // more than two batches of 500
	want := make(map[int64]string, n)
	ids := make([]int64, 0, n)
	for i := range n {
		name := fmt.Sprintf("F%d", i)
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: name,
			Range: model.Range{Start: model.Position{Line: i + 1}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
		if err != nil {
			t.Fatal(err)
		}
		want[id] = name
		ids = append(ids, id)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	got, err := reg.SymbolNames(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != n {
		t.Fatalf("got %d names, want %d", len(got), n)
	}
	for id, name := range want {
		if got[id] != name {
			t.Errorf("symbol %d: name %q, want %q", id, got[id], name)
		}
	}
}
