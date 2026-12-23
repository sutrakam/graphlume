package registry

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/pkg/model"
)

func ftsDataRows(t *testing.T, r *Registry) int64 {
	t.Helper()
	var n int64
	if err := r.db.QueryRowContext(context.Background(), `SELECT count(*) FROM files_fts_data`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAnalyzeLeavesFTSSegmentsAlone(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		f := model.File{Path: fmt.Sprintf("f%d.go", i), Language: "go", ContentHash: fmt.Sprint(i)}
		if err := r.ReplaceFile(ctx, run.ID, &f, nil, nil, WithContent(fmt.Sprintf("package p\nvar word%d = %d\n", i, i))); err != nil {
			t.Fatal(err)
		}
	}
	before := ftsDataRows(t, r)
	if err := r.Analyze(ctx); err != nil {
		t.Fatal(err)
	}
	if after := ftsDataRows(t, r); after != before {
		t.Fatalf("Analyze rewrote the FTS index (%d rows, was %d)", after, before)
	}
	if err := r.OptimizeFTS(ctx); err != nil {
		t.Fatal(err)
	}
	if after := ftsDataRows(t, r); after >= before {
		t.Fatalf("OptimizeFTS did not merge segments (%d rows, was %d)", after, before)
	}
}

// Analyze writes the planner's statistics, so it runs on the writer
// connection: called under a write pass it joins the pass. On a connection of
// the reader pool it was a second writer, and waited on the pass's write lock
// until its deadline.
func TestAnalyzeRunsOnTheWriterConnection(t *testing.T) {
	ctx := context.Background()
	r, db := newDiskRegistry(t)
	publishFiles(t, r, 5, "alpha")
	if _, err := db.ExecWrite(ctx, `DELETE FROM sqlite_stat1`); err != nil {
		t.Fatal(err)
	}

	passCtx, pass, err := db.BeginPass(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pass.Rollback(ctx) }()
	// The pass holds the write lock from here.
	if _, err := db.ExecWrite(passCtx, `UPDATE index_runs SET id = id`); err != nil {
		t.Fatal(err)
	}
	callCtx, cancel := context.WithTimeout(passCtx, 3*time.Second)
	defer cancel()
	if err := r.Analyze(callCtx); err != nil {
		t.Fatalf("Analyze under a write pass: %v", err)
	}
	if err := pass.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if n := mustCount(t, db, `SELECT count(*) FROM sqlite_stat1`); n == 0 {
		t.Error("Analyze left no statistics")
	}
}
