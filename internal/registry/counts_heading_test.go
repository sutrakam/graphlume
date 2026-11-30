package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Headings are indexed for search and not counted as symbols (audit W-14).
func TestCountsLeaveHeadingsOutOfSymbols(t *testing.T) {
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
	md := model.File{Path: "README.md", Language: "markdown", ContentHash: "m", ParseStatus: "ok"}
	mid, _ := w.AddFile(ctx, &md)
	gf := model.File{Path: "a.go", Language: "go", ContentHash: "g", ParseStatus: "ok"}
	gid, _ := w.AddFile(ctx, &gf)
	for _, s := range []model.Symbol{
		{FileID: mid, Kind: model.KindHeading, Name: "Install", FQN: "README.md#Install"},
		{FileID: gid, Kind: model.KindFunction, Name: "A", FQN: "a.A"},
	} {
		s.Range = model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 1}}
		s.Confidence, s.Source = model.ConfidenceHigh, model.SourceSourceCode
		if _, err := w.AddSymbol(ctx, &s); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	c, err := r.Counts(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c.Symbols != 1 || c.Headings != 1 {
		t.Fatalf("symbols %d headings %d; want 1 and 1", c.Symbols, c.Headings)
	}
	secs, err := r.DocSections(ctx, run.ID, mid)
	if err != nil || len(secs) != 1 || secs[0].Name != "Install" {
		t.Fatalf("DocSections = %+v, %v", secs, err)
	}
}
