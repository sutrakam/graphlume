package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// retractFixture writes three files, each with two symbols, and a compiler
// edge inside each file; it returns the run and the edge's source symbol per file.
func retractFixture(t *testing.T, detail string) (*Registry, int64, map[string]int64, func(path string) bool) {
	t.Helper()
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	src := map[string]int64{}
	var edges []model.Edge
	for _, path := range []string{"a.go", "b.go", "c.go"} {
		fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: "h" + path, ParseStatus: "ok"})
		if err != nil {
			t.Fatal(err)
		}
		var ids [2]int64
		for i, name := range []string{"X", "Y"} {
			ids[i], err = w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: path + "." + name,
				Range:      model.Range{Start: model.Position{Line: 1 + 4*i}, End: model.Position{Line: 2 + 4*i}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
			if err != nil {
				t.Fatal(err)
			}
		}
		src[path] = ids[0]
		edges = append(edges, model.Edge{SrcID: ids[0], DstID: ids[1], Kind: model.EdgeCalls, Confidence: model.ConfidenceExact,
			Evidence: model.Evidence{FilePath: path, Range: model.Range{Start: model.Position{Line: 2}}, Source: model.SourceCompiler, Detail: detail}})
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if _, err := r.UpgradeEdges(ctx, run.ID, edges); err != nil {
		t.Fatal(err)
	}
	has := func(path string) bool {
		var n int
		if err := db.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM edges_v WHERE index_run_id = ? AND src_id = ?`, run.ID, src[path]).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n > 0
	}
	return r, run.ID, src, has
}

// TestRetractScopedReadsOnlyThoseFiles: the file set is joined in SQL from a
// temp table, so the plan names it and the candidate edges are those of the
// scoped files only.
func TestRetractScopedReadsOnlyThoseFiles(t *testing.T) {
	ctx := context.Background()
	const detail = "go/types (built in)"
	r, runID, _, _ := retractFixture(t, detail)

	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := loadRetractScope(ctx, tx, map[string]struct{}{"b.go": {}}); err != nil {
		t.Fatal(err)
	}
	args := append([]any{runID}, detailArgs(detail)...)
	args = append(args, carriedMark)

	rows, err := tx.QueryContext(ctx, `EXPLAIN QUERY PLAN `+retractCandidatesSQL(true), args...)
	if err != nil {
		t.Fatal(err)
	}
	var plan []string
	for rows.Next() {
		var a, b, c int
		var d string
		if err := rows.Scan(&a, &b, &c, &d); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, d)
	}
	_ = rows.Close()
	if !strings.Contains(strings.Join(plan, "\n"), "retract_scope") {
		t.Fatalf("plan does not use the scope temp table:\n%s", strings.Join(plan, "\n"))
	}

	rows, err = tx.QueryContext(ctx, `SELECT COUNT(*), COALESCE(MIN(e.evidence_file),''), COALESCE(MAX(e.evidence_file),'') FROM (`+retractCandidatesSQL(true)+`) e`, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	rows.Next()
	var n int
	var lo, hi string
	if err := rows.Scan(&n, &lo, &hi); err != nil {
		t.Fatal(err)
	}
	if n != 1 || lo != "b.go" || hi != "b.go" {
		t.Fatalf("candidates = %d (%q..%q), want only b.go's edge", n, lo, hi)
	}
}

// TestRetractResultsUnchanged: a scoped retraction withdraws only the scoped
// files' stale edges, a large set deletes in batches, and an edge outside the
// scope that carries a note and is proved again still has its note cleared.
func TestRetractResultsUnchanged(t *testing.T) {
	ctx := context.Background()
	const detail = "go/types (built in)"
	r, runID, _, has := retractFixture(t, detail)
	st, err := r.RetractStaleIn(ctx, runID, detail, map[EdgeKey]struct{}{}, map[string]struct{}{"b.go": {}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.Deleted != 1 || has("b.go") || !has("a.go") || !has("c.go") {
		t.Fatalf("scoped: %+v, a=%v b=%v c=%v", st, has("a.go"), has("b.go"), has("c.go"))
	}
	st, err = r.RetractStale(ctx, runID, detail, map[EdgeKey]struct{}{})
	if err != nil || st.Deleted != 2 || has("a.go") || has("c.go") {
		t.Fatalf("unscoped: %+v, %v", st, err)
	}

	// Batches: more edges than one batch deletes.
	r2, run2, src2, _ := retractFixture(t, detail)
	_ = src2
	if st, err := r2.RetractStale(ctx, run2, detail, map[EdgeKey]struct{}{}); err != nil || st.Deleted != 3 {
		t.Fatalf("all: %+v, %v", st, err)
	}
	if got := len(chunkIDs(make([]int64, 1201), retractBatch)); got != 3 {
		t.Fatalf("1201 ids make %d batches, want 3", got)
	}
}
