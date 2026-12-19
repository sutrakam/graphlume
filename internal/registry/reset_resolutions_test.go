package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// resetFixture is a committed run of three files. Each holds X and Y, a
// call of Y at line 2 the resolver bound and one at line 3 a compiler
// settled, and four edges X -> Y:
//
//	CALLS    line 2  source_code  the resolver's edge of the line-2 reference
//	CALLS    line 3  compiler     exact
//	EXPOSES  line 2  source_code  an analysis edge, not a resolver kind
//	CALLS    line 9  source_code  a resolver edge no reference accounts for
//
// a.go also has a REFERENCES edge at line 2 stored by path, as an edge
// written while the run held no file of that path is.
func resetFixture(t *testing.T) (r *Registry, runID int64, files map[string]int64) {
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
	files = map[string]int64{}
	type pair struct{ x, y int64 }
	syms := map[string]pair{}
	paths := []string{"a.go", "b.go", "c.go"}
	for _, path := range paths {
		fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: "h" + path, ParseStatus: "ok"})
		if err != nil {
			t.Fatal(err)
		}
		files[path] = fid
		var ids [2]int64
		for i, name := range []string{"X", "Y"} {
			ids[i], err = w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: path + "." + name,
				Range:      model.Range{Start: model.Position{Line: 1 + 4*i}, End: model.Position{Line: 2 + 4*i}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
			if err != nil {
				t.Fatal(err)
			}
		}
		syms[path] = pair{ids[0], ids[1]}
		for _, line := range []int{2, 3} {
			if err := w.AddReference(ctx, fid, Reference{Name: "Y", Kind: "reference.call", Line: line, Col: 1}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecWrite(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, path := range paths {
		s := syms[path]
		exec(`UPDATE symbol_references SET resolution = 'resolved', resolved_symbol_id = ?, resolution_source = 'resolver'
		       WHERE file_id = ? AND start_line = 2`, s.y, files[path])
		exec(`UPDATE symbol_references SET resolution = 'resolved', resolved_symbol_id = ?, resolution_source = 'compiler'
		       WHERE file_id = ? AND start_line = 3`, s.y, files[path])
		for _, e := range []struct {
			kind, confidence, source string
			line                     int
		}{
			{"CALLS", "high", "source_code", 2},
			{"CALLS", "exact", "compiler", 3},
			{"EXPOSES", "medium", "source_code", 2},
			{"CALLS", "high", "source_code", 9},
		} {
			exec(`INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source)
			      VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, run.ID, s.x, s.y, e.kind, e.confidence, path, e.line, e.source)
		}
	}
	exec(store.EnsureEdgeKindSQL, "REFERENCES")
	exec(`INSERT INTO edges (index_run_id, src_id, dst_id, kind_id, confidence, evidence_file_id, evidence_path, evidence_line, source_id)
	      VALUES (?, ?, ?, (SELECT id FROM edge_kinds WHERE name = 'REFERENCES'), 'high', NULL, 'a.go', 2,
	              (SELECT id FROM edge_sources WHERE name = 'source_code'))`, run.ID, syms["a.go"].x, syms["a.go"].y)
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return r, run.ID, files
}

// resetEdges lists a file's edges as "KIND:line:source", by id or by path.
func resetEdges(t *testing.T, r *Registry, runID int64, path string) []string {
	t.Helper()
	rows, err := r.db.QueryContext(context.Background(), `
		SELECT kind || ':' || evidence_line || ':' || source FROM edges_v
		 WHERE index_run_id = ? AND evidence_file = ? ORDER BY kind, evidence_line, source`, runID, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func resetCount(t *testing.T, r *Registry, q string, args ...any) int {
	t.Helper()
	var n int
	if err := r.db.QueryRowContext(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestResetFileResolutionsRemovesOnlyTheResolversEdges: a reset of one file
// removes the resolver's edges of the references it resets, those stored by
// path included, and nothing else: no compiler edge anywhere, no analysis
// edge, no resolver edge without a reset reference, no edge of another file.
func TestResetFileResolutionsRemovesOnlyTheResolversEdges(t *testing.T) {
	ctx := context.Background()
	r, runID, files := resetFixture(t)
	const exactQ = `SELECT count(*) FROM edges_v WHERE index_run_id = ? AND confidence = 'exact' AND source = 'compiler'`
	if n := resetCount(t, r, exactQ, runID); n != 3 {
		t.Fatalf("fixture has %d exact edges, want 3", n)
	}
	untouched := "CALLS:2:source_code CALLS:3:compiler CALLS:9:source_code EXPOSES:2:source_code"

	refs, edges, err := r.ResetFileResolutions(ctx, runID, []int64{files["a.go"]})
	if err != nil {
		t.Fatal(err)
	}
	if refs != 1 || edges != 2 {
		t.Errorf("reset %d reference(s) and %d edge(s), want 1 and 2 (the line-2 CALLS and the REFERENCES stored by path)", refs, edges)
	}
	if got, want := strings.Join(resetEdges(t, r, runID, "a.go"), " "), "CALLS:3:compiler CALLS:9:source_code EXPOSES:2:source_code"; got != want {
		t.Errorf("a.go keeps %q, want %q", got, want)
	}
	for _, path := range []string{"b.go", "c.go"} {
		if got := strings.Join(resetEdges(t, r, runID, path), " "); got != untouched {
			t.Errorf("%s was not reset and holds %q, want %q", path, got, untouched)
		}
	}
	if n := resetCount(t, r, exactQ, runID); n != 3 {
		t.Errorf("%d exact edges after resetting a file, want 3: a reset never removes what a compiler proved", n)
	}
	if n := resetCount(t, r, `SELECT count(*) FROM symbol_references WHERE file_id = ? AND resolution = 'resolved' AND resolution_source = 'compiler'`, files["a.go"]); n != 1 {
		t.Errorf("%d compiler-settled reference(s) of a.go still resolved, want 1", n)
	}
	if n := resetCount(t, r, `SELECT count(*) FROM symbol_references WHERE file_id = ? AND resolution = 'pending'`, files["a.go"]); n != 1 {
		t.Errorf("%d pending reference(s) in a.go, want 1", n)
	}

	// The whole run (`resolve --re-resolve`): the same rule for every file.
	_, edges, err = r.ResetHeuristicResolutions(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if edges != 2 {
		t.Errorf("the whole-run reset dropped %d edge(s), want 2 (the line-2 CALLS of b.go and c.go)", edges)
	}
	for _, path := range []string{"a.go", "b.go", "c.go"} {
		if got, want := strings.Join(resetEdges(t, r, runID, path), " "), "CALLS:3:compiler CALLS:9:source_code EXPOSES:2:source_code"; got != want {
			t.Errorf("%s holds %q after the whole-run reset, want %q", path, got, want)
		}
	}
	if n := resetCount(t, r, exactQ, runID); n != 3 {
		t.Errorf("%d exact edges after the whole-run reset, want 3", n)
	}
}

// TestResetResolutionsReadsOnlyTheFilesEdges: the reset finds a file's edges
// through the two evidence indexes. Matched on the view's computed
// evidence_file it read every edge of the run, per chunk of files.
func TestResetResolutionsReadsOnlyTheFilesEdges(t *testing.T) {
	ctx := context.Background()
	r, runID, files := resetFixture(t)
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for name, c := range map[string]struct {
		n    int
		args []any
	}{
		"files":     {2, []any{runID, files["a.go"], files["b.go"], runID, files["a.go"], files["b.go"]}},
		"whole run": {-1, []any{runID, runID}},
	} {
		plan := compilerPlanOf(t, tx, resetResolutionsSQL(c.n), c.args...)
		for _, index := range []string{"idx_edges_evidence (evidence_file_id=?)", "idx_edges_evidence_path (evidence_path=? AND index_run_id=?)"} {
			if !strings.Contains(plan, index) {
				t.Errorf("%s: the plan does not use %s:\n%s", name, index, plan)
			}
		}
		for _, line := range strings.Split(plan, "\n") {
			if strings.Contains(line, " e ") && (strings.HasPrefix(strings.TrimSpace(line), "SCAN") || strings.Contains(line, "edges_identity")) {
				t.Errorf("%s: the plan reads the run's edges, not the files':\n%s", name, plan)
			}
		}
	}
}
