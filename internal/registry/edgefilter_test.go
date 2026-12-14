package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// viewTail is the WHERE tail the edge queries built on edges_v before they
// read edges directly: the reference the parity test holds them to.
func viewTail(filter EdgeFilter, excludeKinds []string) (string, []any) {
	var where string
	var args []any
	mark := func(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }
	if len(filter.Kinds) > 0 {
		where += ` AND e.kind IN (` + mark(len(filter.Kinds)) + `)`
		for _, k := range filter.Kinds {
			args = append(args, k)
		}
	}
	if len(excludeKinds) > 0 {
		where += ` AND e.kind NOT IN (` + mark(len(excludeKinds)) + `)`
		for _, k := range excludeKinds {
			args = append(args, k)
		}
	}
	if rank := filter.MinConfidence.Rank(); rank > 0 {
		where += ` AND ` + fmt.Sprintf(confidenceRankCase, "e.confidence") + ` >= ?`
		args = append(args, rank)
	}
	if w, wargs := withinColumnSQL("e.evidence_file", filter.Within); w != "" {
		where += w
		args = append(args, wargs...)
	}
	if len(filter.ExcludeFiles) > 0 {
		b, _ := json.Marshal(filter.ExcludeFiles)
		where += ` AND e.evidence_file NOT IN (SELECT value FROM json_each(?))`
		args = append(args, string(b))
	}
	return where, args
}

type edgeRow struct {
	Src, Dst     int64
	Kind, Conf   string
	Source, File string
	Line         int
}

func rowsOf(hits []EdgeHit) []edgeRow {
	out := make([]edgeRow, len(hits))
	for i, h := range hits {
		out[i] = edgeRow{h.SrcID, h.DstID, h.Kind, h.Confidence, h.Source, h.EvidenceFile, h.EvidenceLine}
	}
	return out
}

func viewPage(t *testing.T, r *Registry, run, sym int64, incoming bool, filter EdgeFilter) ([]edgeRow, int) {
	t.Helper()
	ctx := context.Background()
	where := "e.index_run_id = ? AND e.dst_id = ?"
	if !incoming {
		where = "e.index_run_id = ? AND e.src_id = ?"
	}
	tail, targs := viewTail(filter, nil)
	args := append([]any{run, sym}, targs...)
	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM edges_v e WHERE `+where+tail, args...).Scan(&total); err != nil {
		t.Fatal(err)
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.src_id, e.dst_id, e.kind, e.confidence, e.source, e.evidence_file, e.evidence_line
		  FROM edges_v e
		  JOIN symbols src  ON src.id = e.src_id
		  JOIN files   srcf ON srcf.id = src.file_id
		  JOIN symbols dst  ON dst.id = e.dst_id
		 WHERE `+where+tail+`
		 ORDER BY `+fmt.Sprintf(confidenceRankCase, "e.confidence")+` DESC, srcf.path, e.evidence_line, e.id`, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []edgeRow
	for rows.Next() {
		var e edgeRow
		if err := rows.Scan(&e.Src, &e.Dst, &e.Kind, &e.Conf, &e.Source, &e.File, &e.Line); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out, total
}

func viewCount(t *testing.T, r *Registry, q string, args ...any) int {
	t.Helper()
	var n int
	if err := r.db.QueryRowContext(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestEdgeQueriesMatchTheViewForm: reading edges directly answers what the
// edges_v form answered, row for row and in the same order, for every kind
// of filter, an evidence path held as a file id and one held as a path.
func TestEdgeQueriesMatchTheViewForm(t *testing.T) {
	r, f := newAnswersFixture(t)
	ctx := context.Background()
	target := f.sym("t.go", "go", "target", "function", 1, 5, 0)
	kinds := []string{"CALLS", "REFERENCES", "INSTANTIATES"}
	confs := []string{"high", "medium", "low"}
	var callers []int64
	for i := 0; i < 30; i++ {
		file := fmt.Sprintf("src/c%02d.go", i%7)
		src := f.sym(file, "go", fmt.Sprintf("caller%02d", i), "function", i+1, i+2, 0)
		callers = append(callers, src)
		ev := file
		if i%4 == 0 {
			ev = "vendor/outside.go" // no file of the run: kept as evidence_path
		}
		f.edge(src, target, kinds[i%3], confs[(i/3)%3], ev, i%5+1)
		f.edge(target, src, kinds[(i+1)%3], confs[i%3], ev, i%5+1)
	}
	filters := []EdgeFilter{
		{},
		{Kinds: []string{"CALLS"}},
		{Kinds: []string{"CALLS", "INSTANTIATES"}, MinConfidence: model.ConfidenceMedium},
		{Kinds: []string{"NO_SUCH_KIND"}},
		{MinConfidence: model.ConfidenceHigh},
		{Within: "src/"},
		{Within: "vendor/outside.go"},
		{ExcludeFiles: []string{"src/c01.go", "vendor/outside.go"}},
		{Kinds: []string{"CALLS"}, Within: "src/", ExcludeFiles: []string{"src/c03.go"}},
	}
	for fi, flt := range filters {
		for _, incoming := range []bool{true, false} {
			got, total, err := r.EdgePage(ctx, f.run, target, incoming, 100, 0, flt)
			if err != nil {
				t.Fatal(err)
			}
			want, wantTotal := viewPage(t, r, f.run, target, incoming, flt)
			if total != wantTotal || !slices.Equal(rowsOf(got), want) {
				t.Errorf("filter %d incoming=%v: EdgePage = %d %+v, the view form gives %d %+v", fi, incoming, total, rowsOf(got), wantTotal, want)
			}

			hits, err := r.edgesFor(ctx, f.run, target, 100, incoming, flt)
			if err != nil {
				t.Fatal(err)
			}
			gotSet := rowsOf(hits)
			cmp := func(a, b edgeRow) int {
				return strings.Compare(fmt.Sprint(a), fmt.Sprint(b))
			}
			slices.SortFunc(gotSet, cmp)
			wantSet := slices.Clone(want)
			slices.SortFunc(wantSet, cmp)
			if !slices.Equal(gotSet, wantSet) {
				t.Errorf("filter %d incoming=%v: edgesFor rows differ from the view form", fi, incoming)
			}
		}

		tail, targs := viewTail(flt, nil)
		if got, want := mustInt(t)(r.IncomingSourceCount(ctx, f.run, target, flt)),
			viewCount(t, r, `SELECT COUNT(DISTINCT e.src_id) FROM edges_v e WHERE e.index_run_id = ? AND e.dst_id = ?`+tail, append([]any{f.run, target}, targs...)...); got != want {
			t.Errorf("filter %d: IncomingSourceCount = %d, view %d", fi, got, want)
		}
		xtail, xargs := viewTail(flt, []string{"REFERENCES"})
		if got, want := mustInt(t)(r.IncomingEdgeCount(ctx, f.run, target, flt, []string{"REFERENCES"})),
			viewCount(t, r, `SELECT COUNT(*) FROM edges_v e WHERE e.index_run_id = ? AND e.dst_id = ?`+xtail, append([]any{f.run, target}, xargs...)...); got != want {
			t.Errorf("filter %d: IncomingEdgeCount = %d, view %d", fi, got, want)
		}
		ids := append([]int64{target}, callers[:5]...)
		counts, err := r.OutgoingEdgeCounts(ctx, f.run, ids, flt)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range ids {
			want := viewCount(t, r, `SELECT COUNT(*) FROM edges_v e WHERE e.index_run_id = ? AND e.src_id = ?`+tail, append([]any{f.run, id}, targs...)...)
			if counts[id] != want {
				t.Errorf("filter %d: OutgoingEdgeCounts[%d] = %d, view %d", fi, id, counts[id], want)
			}
		}
	}
}

func mustInt(t *testing.T) func(int, error) int {
	return func(n int, err error) int {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
}

// BenchmarkEdgePageKindFilter: callers of one hub with 20,000 incoming
// edges of three kinds, a page of 50 CALLS edges, on an on-disk store.
func BenchmarkEdgePageKindFilter(b *testing.B) {
	ctx := context.Background()
	db := openDiskStore(b, filepath.Join(b.TempDir(), "index.db"))
	b.Cleanup(func() { _ = db.Close() })
	r := New(db)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		b.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO files (index_run_id, path, language, content_hash) VALUES (?1, 'hub.go', 'go', 'h')`,
		`INSERT INTO symbols (index_run_id, file_id, kind, name, fqn, start_line, end_line, exported, confidence, source, param_count)
		 SELECT ?1, f.id, 'function', 'hub', 'hub.go:hub', 1, 2, 0, 'high', 'source_code', 0 FROM files f WHERE f.index_run_id = ?1`,
		`INSERT INTO symbols (index_run_id, file_id, kind, name, fqn, start_line, end_line, exported, confidence, source, param_count)
		 WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 20000)
		 SELECT ?1, f.id, 'function', 'c' || i, 'hub.go:c' || i, i + 10, i + 10, 0, 'high', 'source_code', 0
		   FROM n, files f WHERE f.index_run_id = ?1`,
		`INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source)
		 SELECT ?1, s.id, h.id, CASE s.id % 3 WHEN 0 THEN 'CALLS' WHEN 1 THEN 'REFERENCES' ELSE 'INSTANTIATES' END,
		        CASE s.id % 2 WHEN 0 THEN 'high' ELSE 'medium' END, 'hub.go', s.start_line, 'source_code'
		   FROM symbols s, symbols h
		  WHERE s.index_run_id = ?1 AND h.index_run_id = ?1 AND h.name = 'hub' AND s.name <> 'hub'`,
	} {
		if _, err := db.ExecWrite(ctx, q, run.ID); err != nil {
			b.Fatalf("%s: %v", q, err)
		}
	}
	var hub int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM symbols WHERE index_run_id = ? AND name = 'hub'`, run.ID).Scan(&hub); err != nil {
		b.Fatal(err)
	}
	filter := EdgeFilter{Kinds: []string{"CALLS"}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		page, total, err := r.EdgePage(ctx, run.ID, hub, true, 50, 0, filter)
		if err != nil || len(page) != 50 || total == 0 {
			b.Fatalf("page=%d total=%d err=%v", len(page), total, err)
		}
	}
}
