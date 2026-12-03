package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestFileHashesRoundTripThroughBothReplacePaths(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, _ := r.BeginRun(ctx, "auto", "rev")
	syms := []model.Symbol{inplaceSym(-1, model.KindFunction, "F", 1, 2, 0)}
	h1 := FileHashes{Summary: "s1", Tables: "t1"}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "1"}, syms, nil,
		AllowCommittedRun(), WithFileHashes(h1)); err != nil {
		t.Fatal(err)
	}
	got, ok, err := r.StoredFileHashes(ctx, run.ID, "a.go")
	if err != nil || !ok || got != h1 {
		t.Fatalf("after v1 write: %+v %v %v, want %+v", got, ok, err, h1)
	}
	h2 := FileHashes{Summary: "s2"}
	syms = []model.Symbol{inplaceSym(-1, model.KindFunction, "F", 1, 3, 0)}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "2"}, syms, nil,
		AllowCommittedRun(), WithStableIdentity(), WithFileHashes(h2)); err != nil {
		t.Fatal(err)
	}
	if got, ok, err = r.StoredFileHashes(ctx, run.ID, "a.go"); err != nil || !ok || got != h2 {
		t.Fatalf("after in-place write: %+v %v %v, want %+v", got, ok, err, h2)
	}
	// Written without hashes: no row, so the next pass treats every family as changed.
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "3"}, syms, nil,
		AllowCommittedRun(), WithStableIdentity()); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := r.StoredFileHashes(ctx, run.ID, "a.go"); ok {
		t.Error("a write without hashes left the previous row in place")
	}
}
