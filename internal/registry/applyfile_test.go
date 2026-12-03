package registry

import (
	"context"
	"errors"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestApplyFileRollsBackEverythingOnFailure(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	old := model.File{Path: "a.go", Language: "go", ContentHash: "old"}
	if err := r.ReplaceFile(ctx, run.ID, &old, nil, nil); err != nil {
		t.Fatal(err)
	}

	boom := errors.New("boom")
	f := model.File{Path: "a.go", Language: "go", ContentHash: "new"}
	err = r.ApplyFile(ctx, run.ID, &f, nil, nil, func(w *FileTx) error {
		if err := w.ReplaceFileReferences(ctx, run.ID, f.ID, []Reference{{Name: "x", Kind: "call", Line: 1}}, nil); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("ApplyFile: %v, want boom", err)
	}
	var hash string
	if err := db.QueryRowContext(ctx, `SELECT content_hash FROM files WHERE index_run_id = ? AND path = 'a.go'`, run.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash != "old" {
		t.Fatalf("after a failed ApplyFile the file row has hash %q, want the old row", hash)
	}
	if n := mustCount(t, db, `SELECT count(*) FROM symbol_references WHERE index_run_id = ?`, run.ID); n != 0 {
		t.Fatalf("%d references survived a rolled-back ApplyFile", n)
	}

	err = r.ApplyFile(ctx, run.ID, &f, nil, nil, func(w *FileTx) error {
		return w.ReplaceFileReferences(ctx, run.ID, f.ID, []Reference{{Name: "x", Kind: "call", Line: 1}}, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := mustCount(t, db, `SELECT count(*) FROM symbol_references WHERE file_id = ?`, f.ID); n != 1 {
		t.Fatalf("references = %d, want 1", n)
	}
}

func TestFileTxRefusesAnotherFile(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "a.go", Language: "go", ContentHash: "h"}
	err = r.ApplyFile(ctx, run.ID, &f, nil, nil, func(w *FileTx) error {
		return w.AddGeneratedFrom(ctx, run.ID, f.ID+1, nil)
	})
	if err == nil {
		t.Fatal("a FileTx wrote rows for a file it does not hold")
	}
}
