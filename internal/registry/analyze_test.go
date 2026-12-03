package registry

import (
	"context"
	"fmt"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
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
