package mcp

import (
	"context"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestRefreshAdvancesCSRSnapshot: a call whose edit check re-indexed files
// builds the CSR graph's next generation before it reads, so the update
// pass, not a later reader, pays for it. A check that wrote nothing leaves
// the published generation alone.
func TestRefreshAdvancesCSRSnapshot(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, time.Now().Unix); err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "a.go", Language: "go", ParseStatus: "ok"}
	if _, err := w.AddFile(ctx, &f); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	g := graph.New(db, graph.WithCSR())
	if err := g.Warm(ctx); err != nil {
		t.Fatal(err)
	}
	s := &Server{deps: Deps{Graph: g}}
	_, seq0, _ := g.CSRGeneration()

	reg.MarkMutated(ctx, run.ID)
	s.advanceSnapshots(ctx, RefreshOutcome{})
	if _, seq, _ := g.CSRGeneration(); seq != seq0 {
		t.Fatalf("a refresh that wrote nothing moved the generation to %d", seq)
	}
	s.advanceSnapshots(ctx, RefreshOutcome{Refreshed: []string{"a.go"}})
	if r, seq, ok := g.CSRGeneration(); !ok || r != run.ID || seq != seq0+1 {
		t.Fatalf("after a refresh the generation is run %d seq %d (ok=%v), want run %d seq %d", r, seq, ok, run.ID, seq0+1)
	}
}
