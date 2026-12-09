package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// proofFixture: web/a.ts defines hello and calls it (one reference), b.py defines greet.
func proofFixture(t *testing.T) (*Registry, int64) {
	t.Helper()
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct{ path, lang, name string }{{"web/a.ts", "typescript", "hello"}, {"b.py", "python", "greet"}} {
		syms := []model.Symbol{{ID: -1, Kind: model.KindFunction, Name: f.name, FQN: f.path + ":" + f.name,
			Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 3}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}}
		file := &model.File{Path: f.path, Language: f.lang, ContentHash: "v1"}
		if err := r.ReplaceFile(ctx, run.ID, file, syms, nil); err != nil {
			t.Fatal(err)
		}
		if err := r.ReplaceFileReferences(ctx, run.ID, file.ID,
			[]Reference{{Name: f.name, Kind: "call", Line: 5, Col: 1}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	return r, run.ID
}

func TestCompilerImportsRoundTrip(t *testing.T) {
	ctx := context.Background()
	r, runID := proofFixture(t)
	in := []CompilerImport{{Project: "typescript\x00web", CacheKey: "k1", ProofDigest: "d1"}, {Project: "python\x00.", CacheKey: "k2", ProofDigest: "d2"}}
	if err := r.RecordCompilerImports(ctx, runID, in); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordCompilerImports(ctx, runID, []CompilerImport{{Project: "python\x00.", CacheKey: "k3", ProofDigest: "d3"}}); err != nil {
		t.Fatal(err)
	}
	got, err := r.CompilerImports(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if got["typescript\x00web"] != in[0] || got["python\x00."].CacheKey != "k3" || len(got) != 2 {
		t.Errorf("records = %+v", got)
	}
}

func TestCompilerProofDigestMovesWithTheProof(t *testing.T) {
	ctx := context.Background()
	r, runID := proofFixture(t)
	ts := func() string {
		d, err := r.CompilerProofDigest(ctx, runID, "web", []string{"typescript", "javascript"})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d0 := ts()
	if ts() != d0 {
		t.Fatal("the digest is not stable")
	}
	exec := func(q string) {
		if _, err := r.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE symbol_references SET resolution = 'unresolved', resolution_source = 'compiler_other' WHERE file_id = (SELECT id FROM files WHERE path = 'b.py')`)
	if ts() != d0 {
		t.Error("a change to b.py moved the digest of web/")
	}
	exec(`UPDATE symbol_references SET resolution = 'unresolved', resolution_source = 'compiler_other' WHERE file_id = (SELECT id FROM files WHERE path = 'web/a.ts')`)
	d1 := ts()
	if d1 == d0 {
		t.Error("a ruled-out reference in web/a.ts did not move the digest")
	}
	exec(`INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source)
	      SELECT index_run_id, id, id, 'calls', 'exact', 'web/a.ts', 5, 1, 'compiler' FROM symbols WHERE name = 'hello'`)
	d2 := ts()
	if d2 == d1 {
		t.Error("a compiler edge evidenced in web/a.ts did not move the digest")
	}
	exec(`UPDATE files SET content_hash = 'v2' WHERE path = 'web/a.ts'`)
	if ts() == d2 {
		t.Error("a content change did not move the digest")
	}
}

func TestApplyStagedProofKeepingLeavesKeptFilesProof(t *testing.T) {
	ctx := context.Background()
	r, runID := proofFixture(t)
	if _, err := r.RecordCompilerCoverage(ctx, runID, "scip-python", []string{"b.py"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.ExecContext(ctx, `UPDATE symbol_references SET resolution = 'unresolved', resolution_source = ? WHERE file_id = (SELECT id FROM files WHERE path = 'b.py')`, ResolutionSourceRuledOut); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ApplyStagedProofKeeping(ctx, runID, 0, map[string][]string{"scip-typescript": {"web/a.ts"}}, []string{"b.py"}); err != nil {
		t.Fatal(err)
	}
	var tools []string
	rows, err := r.db.QueryContext(ctx, `SELECT f.path || '=' || c.tool FROM compiler_coverage c JOIN files f ON f.id = c.file_id ORDER BY f.path`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		tools = append(tools, s)
	}
	_ = rows.Close()
	if len(tools) != 2 || tools[0] != "b.py=scip-python" || tools[1] != "web/a.ts=scip-typescript" {
		t.Errorf("coverage = %v, want b.py kept and web/a.ts recorded", tools)
	}
	var src string
	if err := r.db.QueryRowContext(ctx, `SELECT resolution_source FROM symbol_references WHERE file_id = (SELECT id FROM files WHERE path = 'b.py')`).Scan(&src); err != nil {
		t.Fatal(err)
	}
	if src != ResolutionSourceRuledOut {
		t.Errorf("b.py's ruled-out mark was cleared (source %q)", src)
	}
}
