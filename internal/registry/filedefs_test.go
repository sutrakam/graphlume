package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestFileDefinitionsAndText: one file's definitions come back with their line
// ranges, in position order and without the synthetic file caller, and a file
// whose text the index does not hold is reported as such rather than as an
// error.
func TestFileDefinitionsAndText(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	withText, err := w.AddFile(ctx, &model.File{Path: "a/pay.go", Language: "go", ContentHash: "h1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddFile(ctx, &model.File{Path: "a/blob.go", Language: "go", ContentHash: "h2"}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []model.Symbol{
		{Kind: model.KindFunction, Name: "Charge", Range: model.Range{Start: model.Position{Line: 10}, End: model.Position{Line: 20}}},
		{Kind: model.KindFunction, Name: "Refund", Range: model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 8}}},
		{Kind: model.KindFile, Name: "a/pay.go", Range: model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 20}}},
	} {
		s.FileID, s.FQN = withText, model.DefaultFQN("a/pay.go", s.Name)
		s.Confidence, s.Source = model.ConfidenceHigh, model.SourceSourceCode
		if _, err := w.AddSymbol(ctx, &s); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.IndexFileText(ctx, withText, "a/pay.go", "package a\n"); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	defs, err := r.FileDefinitions(ctx, run.ID, withText)
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) != 2 || defs[0].Name != "Refund" || defs[1].Name != "Charge" {
		t.Fatalf("want Refund then Charge and no file symbol, got %+v", defs)
	}
	if defs[1].Range.Start.Line != 10 || defs[1].Range.End.Line != 20 {
		t.Errorf("the line range is carried: %+v", defs[1].Range)
	}

	text, ok, err := r.FileText(ctx, run.ID, "a/pay.go")
	if err != nil || !ok || text != "package a\n" {
		t.Errorf("FileText(a/pay.go) = %q, %v, %v", text, ok, err)
	}
	if _, ok, err := r.FileText(ctx, run.ID, "a/blob.go"); err != nil || ok {
		t.Errorf("a file with no indexed text is (false, nil), got (%v, %v)", ok, err)
	}
}
