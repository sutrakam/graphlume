package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestReplaceFileHashPendingThenSet(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "a.go", Language: "go", ContentHash: "h1"}
	if err := r.ReplaceFile(ctx, run.ID, &f, nil, nil, WithHashPending()); err != nil {
		t.Fatal(err)
	}
	var h string
	if err := db.QueryRowContext(ctx, `SELECT content_hash FROM files WHERE id = ?`, f.ID).Scan(&h); err != nil {
		t.Fatal(err)
	}
	if h != "" {
		t.Fatalf("content_hash = %q after WithHashPending, want empty", h)
	}
	if f.ContentHash != "h1" {
		t.Fatalf("WithHashPending changed the caller's file: %q", f.ContentHash)
	}
	if err := r.SetFileContentHash(ctx, run.ID, f.ID, "h1"); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT content_hash FROM files WHERE id = ?`, f.ID).Scan(&h); err != nil {
		t.Fatal(err)
	}
	if h != "h1" {
		t.Fatalf("content_hash = %q after SetFileContentHash, want h1", h)
	}
	if err := r.SetFileContentHash(ctx, run.ID+1, f.ID, "h2"); err == nil {
		t.Fatal("SetFileContentHash on a file of another run succeeded")
	}
}
