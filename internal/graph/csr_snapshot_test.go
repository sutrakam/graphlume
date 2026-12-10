package graph

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestCSRMatchesCallSnapshot: a traversal inside a call's snapshot answers
// from the CSR generation only when it is the one at the snapshot's mutation
// sequence; a newer generation, published after the call began, is not mixed
// with the call's SQL reads (the traversal reads SQL instead).
func TestCSRMatchesCallSnapshot(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "i.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if !db.CanSnapshot() {
		t.Skip("store cannot hold a snapshot here")
	}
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
	g := New(db, WithCSR())
	if err := g.Warm(ctx); err != nil {
		t.Fatal(err)
	}
	sctx, release, err := reg.WithSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if c, err := g.csrFor(sctx, run.ID); err != nil || c == nil {
		t.Fatalf("generation at the snapshot's sequence not used: %v %v", c, err)
	}
	reg.MarkMutated(ctx, run.ID)
	if err := g.Advance(ctx); err != nil {
		t.Fatal(err)
	}
	if _, seq, _ := g.CSRGeneration(); seq == 0 {
		t.Fatal("generation did not advance")
	}
	if c, err := g.csrFor(sctx, run.ID); err != nil || c != nil {
		t.Fatalf("a generation newer than the call's snapshot answered: %v %v", c, err)
	}
	if c, err := g.csrFor(ctx, run.ID); err != nil || c == nil {
		t.Fatalf("outside a snapshot the published generation answers: %v %v", c, err)
	}
}
