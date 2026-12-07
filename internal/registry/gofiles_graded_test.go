package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// C-14: a Go file is unproven only when it carries code edges and none of them
// is the type check's. A file with nothing to prove, or only SQL edges, is not.
func TestGoFilesWithOnlyGradedCodeCountsOnlyGuessedCode(t *testing.T) {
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
	file := func(path, lang string) int64 {
		id, err := w.AddFile(ctx, &model.File{Path: path, Language: lang, ContentHash: path})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	fp, fg := file("proven.go", "go"), file("graded.go", "go")
	file("sqlonly.go", "go")
	file("empty.go", "go")
	file("x.py", "python")
	sym := func(fid int64, name string, line int) int64 {
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: name,
			Range: model.Range{Start: model.Position{Line: line}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b := sym(fp, "A", 1), sym(fg, "B", 1)
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	edges := []model.Edge{
		// proven.go: a compiler edge and a graded one; proven.
		{SrcID: a, DstID: b, Kind: model.EdgeCalls, Confidence: model.ConfidenceExact,
			Evidence: model.Evidence{FilePath: "proven.go", Range: model.Range{Start: model.Position{Line: 3}}, Source: model.SourceCompiler, Detail: GoTypesDetail}},
		{SrcID: a, DstID: b, Kind: model.EdgeReferences, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: "proven.go", Range: model.Range{Start: model.Position{Line: 4}}, Source: model.SourceSourceCode}},
		// graded.go: a code edge no compiler wrote; unproven.
		{SrcID: b, DstID: a, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: "graded.go", Range: model.Range{Start: model.Position{Line: 5}}, Source: model.SourceSourceCode}},
		// sqlonly.go: a WRITES edge; no Go compiler proves SQL, so not counted.
		{SrcID: b, DstID: a, Kind: model.EdgeWrites, Confidence: model.ConfidenceLow,
			Evidence: model.Evidence{FilePath: "sqlonly.go", Range: model.Range{Start: model.Position{Line: 6}}, Source: model.SourceSourceCode}},
		// x.py: a graded call in another language; not counted.
		{SrcID: b, DstID: a, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: "x.py", Range: model.Range{Start: model.Position{Line: 7}}, Source: model.SourceSourceCode}},
	}
	if _, err := reg.AddResolvedEdges(ctx, run.ID, edges); err != nil {
		t.Fatal(err)
	}
	n, err := reg.GoFilesWithOnlyGradedCode(ctx, run.ID, GoTypesDetail)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("GoFilesWithOnlyGradedCode = %d, want 1 (graded.go only; empty.go has nothing to prove)", n)
	}
}
