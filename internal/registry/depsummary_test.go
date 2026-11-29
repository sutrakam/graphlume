package registry

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// depRun is a published run for the summary tests: directories with a
// root-level file, a Go test file and a path written with a doubled slash;
// definitions and a file's top-level code; dependencies of every confidence,
// one without evidence, and one that is not a dependency kind. Twenty-four
// filler files keep a one-file change under rollupFullShare.
type depRun struct {
	t    *testing.T
	r    *Registry
	db   *store.DB
	run  int64
	sym  map[string]int64
	file map[string]int64
}

func newDepRun(t *testing.T) *depRun {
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
	d := &depRun{t: t, r: r, db: db, run: run.ID, sym: map[string]int64{}, file: map[string]int64{}}
	type fileSpec struct {
		path string
		syms []string
	}
	files := []fileSpec{
		{"lone/a.go", []string{"A"}}, {"solo/b.go", []string{"B"}}, {"core/c.go", []string{"C", "C2"}},
		{"core/c_test.go", []string{"TestC"}}, {"main.go", []string{"Main"}}, {"e//u.go", []string{"U"}},
	}
	for i := 0; i < 24; i++ {
		files = append(files, fileSpec{fmt.Sprintf("misc/m%02d.go", i), []string{fmt.Sprintf("M%02d", i)}})
	}
	for _, f := range files {
		fid, err := w.AddFile(ctx, &model.File{Path: f.path, Language: "go", ContentHash: f.path})
		if err != nil {
			t.Fatal(err)
		}
		d.file[f.path] = fid
		for i, name := range f.syms {
			id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: f.path + ":" + name,
				Range: model.Range{Start: model.Position{Line: 3 + 10*i}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
			if err != nil {
				t.Fatal(err)
			}
			d.sym[name] = id
		}
	}
	top, err := w.AddSymbol(ctx, &model.Symbol{FileID: d.file["main.go"], Kind: model.KindFile, Name: FileCallerName("main.go"),
		FQN: FileCallerFQN("main.go"), Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
	if err != nil {
		t.Fatal(err)
	}
	d.sym["top"] = top
	for _, e := range []model.Edge{
		d.edge("A", "B", model.EdgeCalls, model.ConfidenceHigh, "lone/a.go", 4),
		d.edge("B", "A", model.EdgeCalls, model.ConfidenceMedium, "solo/b.go", 4),
		d.edge("TestC", "A", model.EdgeCalls, model.ConfidenceExact, "core/c_test.go", 4),
		d.edge("top", "C", model.EdgeImports, model.ConfidenceHigh, "", 0),
		d.edge("C", "U", model.EdgeReferences, model.ConfidenceLow, "core/c.go", 4),
		d.edge("C", "U", model.EdgeCalls, model.ConfidenceMedium, "core/c.go", 5),
		d.edge("C", "C2", model.EdgeCalls, model.ConfidenceHigh, "core/c.go", 6),
		d.edge("C", "B", model.EdgeReads, model.ConfidenceHigh, "core/c.go", 7),
	} {
		if _, err := w.AddEdge(ctx, &e); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return d
}

// edge is a relationship between two of the run's definitions, written at
// file:line ("" for none).
func (d *depRun) edge(src, dst string, kind model.EdgeKind, conf model.Confidence, file string, line int) model.Edge {
	source := model.SourceSourceCode
	if conf == model.ConfidenceExact {
		source = model.SourceCompiler
	}
	return model.Edge{SrcID: d.sym[src], DstID: d.sym[dst], Kind: kind, Confidence: conf,
		Evidence: model.Evidence{FilePath: file, Range: model.Range{Start: model.Position{Line: line}}, Source: source}}
}

// summaryRows is every summary row of the run, readable and sorted, without
// the filler files' directories.
func (d *depRun) summaryRows() []string {
	d.t.Helper()
	rows, err := d.db.QueryContext(context.Background(), `
		SELECT 'dir ' || src_dir || ' -> ' || dst_dir || ' ' || rank_all || '/' || rank_nontest
		  FROM dep_dir_edges WHERE index_run_id = ?1
		UNION ALL
		SELECT 'fanout ' || s.name || ' ' || f.n_low || '/' || f.n_medium || '/' || f.n_high || '/' || f.n_exact
		  FROM dep_symbol_fanout f JOIN symbols s ON s.id = f.src_id WHERE f.index_run_id = ?1
		UNION ALL
		SELECT 'file ' || f.path || ' in ' || fd.dir || CASE fd.is_test WHEN 1 THEN ' (test)' ELSE '' END
		  FROM dep_file_dirs fd JOIN files f ON f.id = fd.file_id
		 WHERE fd.index_run_id = ?1 AND f.path NOT LIKE 'misc/%'`, d.run)
	if err != nil {
		d.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			d.t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		d.t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// assertMatchesTheEdges fails unless the summaries are in use, agree with a
// recompute from the edges, and equal a full sum (which it leaves in place).
func (d *depRun) assertMatchesTheEdges(when string) {
	d.t.Helper()
	ctx := context.Background()
	diff, inUse, err := d.r.VerifyDependencySummaries(ctx, d.run)
	if err != nil {
		d.t.Fatal(err)
	}
	if !inUse {
		d.t.Fatalf("%s: the summaries are not in use", when)
	}
	if len(diff) > 0 {
		d.t.Fatalf("%s: the summaries disagree with the edges:\n%s", when, strings.Join(diff, "\n"))
	}
	kept := d.summaryRows()
	if err := d.r.RefreshFileRollup(ctx, d.run); err != nil {
		d.t.Fatal(err)
	}
	if full := d.summaryRows(); !reflect.DeepEqual(kept, full) {
		d.t.Fatalf("%s: the scoped update left\n%s\nand a full sum gives\n%s", when, strings.Join(kept, "\n"), strings.Join(full, "\n"))
	}
}

func (d *depRun) contains(rows []string, want ...string) {
	d.t.Helper()
	have := map[string]bool{}
	for _, r := range rows {
		have[r] = true
	}
	for _, w := range want {
		if !have[w] {
			d.t.Errorf("missing %q in\n%s", w, strings.Join(rows, "\n"))
		}
	}
}

func (d *depRun) lacks(rows []string, prefixes ...string) {
	d.t.Helper()
	for _, r := range rows {
		for _, p := range prefixes {
			if strings.HasPrefix(r, p) {
				d.t.Errorf("unexpected %q", r)
			}
		}
	}
}

// dirOf is filepath.ToSlash then path.Dir, as rules.go computes a package.
func TestDirOfIsTheRulesDirectory(t *testing.T) {
	for _, c := range []struct {
		path, dir string
		test      bool
	}{
		{"a/b.go", "a", false}, {"x.go", ".", false}, {"a//b.go", "a", false}, {"./a/x.go", "a", false},
		{"a/../b/x_test.go", "b", true}, {"/abs/f.go", "/abs", false}, {"a/b/", "a/b", false},
	} {
		dir, test, ok := dirOf(c.path)
		if !ok || dir != c.dir || test != c.test || dir != path.Dir(filepath.ToSlash(c.path)) {
			t.Errorf("dirOf(%q) = %q, %v, %v; want %q, %v, true", c.path, dir, test, ok, c.dir, c.test)
		}
	}
	if _, _, ok := dirOf(""); ok {
		t.Error("dirOf(\"\") is ok; a file with no path is not in the rules' graph")
	}
}

// A published run's summaries, row by row.
func TestDependencySummariesOfAPublishedRun(t *testing.T) {
	d := newDepRun(t)
	want := []string{
		"dir . -> core 3/3",
		"dir core -> e 2/2",
		"dir core -> lone 4/0",
		"dir lone -> solo 3/3",
		"dir solo -> lone 2/2",
		"fanout (top level of main.go) 1/1/1/0",
		"fanout A 1/1/1/0",
		"fanout B 1/1/0/0",
		"fanout C 2/2/1/0",
		"fanout TestC 1/1/1/1",
		"file core/c.go in core",
		"file core/c_test.go in core (test)",
		"file e//u.go in e",
		"file lone/a.go in lone",
		"file main.go in .",
		"file solo/b.go in solo",
	}
	if got := d.summaryRows(); !reflect.DeepEqual(got, want) {
		t.Fatalf("summaries:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	d.assertMatchesTheEdges("after publishing")
}

// A replaced file's old dependencies leave the summaries, inbound ones
// included (top's import of C), and its new ones come in, by the scoped
// update.
func TestDependencySummariesFollowAReplacedFile(t *testing.T) {
	ctx := context.Background()
	d := newDepRun(t)
	if err := d.r.ReplaceFile(ctx, d.run, &model.File{Path: "core/c.go", Language: "go", ContentHash: "c2"},
		[]model.Symbol{{ID: -1, Kind: model.KindFunction, Name: "C", FQN: "core/c.go:C",
			Range: model.Range{Start: model.Position{Line: 3}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}},
		[]model.Edge{{SrcID: -1, DstID: d.sym["B"], Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: "core/c.go", Range: model.Range{Start: model.Position{Line: 4}}, Source: model.SourceSourceCode}}},
		AllowCommittedRun()); err != nil {
		t.Fatal(err)
	}
	full, err := d.r.UpdateFileRollup(ctx, d.run)
	if err != nil {
		t.Fatal(err)
	}
	if full {
		t.Fatal("a one-file change rewrote the whole rollup; this test is about the scoped update")
	}
	rows := d.summaryRows()
	d.contains(rows, "dir core -> solo 3/3", "dir core -> lone 4/0", "fanout C 1/1/1/0")
	d.lacks(rows, "dir core -> e", "dir . -> core", "fanout (top level of main.go)", "fanout C2")
	d.assertMatchesTheEdges("after replacing core/c.go")
}

// Two files in directories of their own that depend only on each other,
// deleted in one pass: no file still in the run is touched, and their
// directories are known only from the rows dep_file_dirs kept for them.
func TestDependencySummariesForgetFilesDeletedTogether(t *testing.T) {
	ctx := context.Background()
	d := newDepRun(t)
	ids := map[string]int64{}
	for _, f := range []struct{ path, name string }{{"x/p.go", "P"}, {"y/q.go", "Q"}} {
		if err := d.r.ReplaceFile(ctx, d.run, &model.File{Path: f.path, Language: "go", ContentHash: f.path},
			[]model.Symbol{{ID: -1, Kind: model.KindFunction, Name: f.name, FQN: f.path + ":" + f.name,
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}}, nil, AllowCommittedRun()); err != nil {
			t.Fatal(err)
		}
		var id int64
		if err := d.db.QueryRowContext(ctx, `SELECT id FROM symbols WHERE index_run_id = ? AND name = ?`, d.run, f.name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[f.name] = id
	}
	ev := func(file string) model.Evidence {
		return model.Evidence{FilePath: file, Range: model.Range{Start: model.Position{Line: 2}}, Source: model.SourceSourceCode}
	}
	if _, err := d.r.AddResolvedEdges(ctx, d.run, []model.Edge{
		{SrcID: ids["P"], DstID: ids["Q"], Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh, Evidence: ev("x/p.go")},
		{SrcID: ids["Q"], DstID: ids["P"], Kind: model.EdgeCalls, Confidence: model.ConfidenceMedium, Evidence: ev("y/q.go")},
	}); err != nil {
		t.Fatal(err)
	}
	if full, err := d.r.UpdateFileRollup(ctx, d.run); err != nil || full {
		t.Fatalf("UpdateFileRollup = %v, %v; want the scoped update", full, err)
	}
	d.contains(d.summaryRows(), "dir x -> y 3/3", "dir y -> x 2/2")
	d.assertMatchesTheEdges("after adding x/p.go and y/q.go")

	for _, p := range []string{"x/p.go", "y/q.go"} {
		if err := d.r.DeleteFile(ctx, d.run, p, AllowCommittedRun()); err != nil {
			t.Fatal(err)
		}
	}
	var touched int
	if err := d.db.QueryRowContext(ctx, `SELECT count(*) FROM file_rollup_dirty t JOIN files f ON f.id = t.file_id
		WHERE t.index_run_id = ?`, d.run).Scan(&touched); err != nil {
		t.Fatal(err)
	}
	if touched != 0 {
		t.Fatalf("%d files still in the run are touched; this test is about the case where none is", touched)
	}
	if full, err := d.r.UpdateFileRollup(ctx, d.run); err != nil || full {
		t.Fatalf("UpdateFileRollup = %v, %v; want the scoped update", full, err)
	}
	d.lacks(d.summaryRows(), "dir x", "dir y", "fanout P", "fanout Q", "file x/", "file y/")
	d.assertMatchesTheEdges("after deleting x/p.go and y/q.go together")
}

// A first index sets indexes and triggers aside while it loads. The
// summaries' indexes serve a foreign key and the scoped update, so they are
// not among them, and the rollup triggers the summaries rely on are restored
// with the rest (TestDeferAndRestoreReturnTheSchemaExactly).
func TestBulkLoadKeepsTheDependencySummaryIndexes(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	if _, err := r.DeferBulkObjects(ctx); err != nil {
		t.Fatal(err)
	}
	during := schemaObjects(t, db.DB)
	for _, name := range []string{"idx_dep_file_dirs_run_dir", "idx_dep_symbol_fanout_medium", "idx_dep_symbol_fanout_src_fk"} {
		if _, ok := during[name]; !ok {
			t.Errorf("index %s was set aside for the load", name)
		}
	}
	if _, err := r.RestoreDeferred(ctx); err != nil {
		t.Fatal(err)
	}
}

// VerifyDependencySummaries finds a row no edge stands for, and does not
// compare summaries no rule reads.
func TestVerifyDependencySummariesFindsAStaleRow(t *testing.T) {
	ctx := context.Background()
	d := newDepRun(t)
	if _, err := d.db.ExecContext(ctx, `UPDATE dep_dir_edges SET rank_all = 1 WHERE index_run_id = ? AND src_dir = 'lone'`, d.run); err != nil {
		t.Fatal(err)
	}
	diff, inUse, err := d.r.VerifyDependencySummaries(ctx, d.run)
	if err != nil || !inUse || len(diff) != 1 || !strings.Contains(diff[0], "lone -> solo") {
		t.Fatalf("VerifyDependencySummaries = %q, %v, %v; want one line about lone -> solo", diff, inUse, err)
	}
	if err := d.r.MarkFileRollupStale(ctx, d.run); err != nil {
		t.Fatal(err)
	}
	if diff, inUse, err := d.r.VerifyDependencySummaries(ctx, d.run); err != nil || inUse || diff != nil {
		t.Fatalf("with the run marked for a sum: %q, %v, %v; want nothing compared", diff, inUse, err)
	}
}
