package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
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

// legacyProofDigestSQL is the statement CompilerProofDigest ran before it read
// edges by file: the same value, found by reading every edge of the run once
// per file. Kept so the test can hold the two to one answer.
const legacyProofDigestSQL = `
		SELECT f.path, f.content_hash,
		       COALESCE((SELECT tool FROM compiler_coverage c WHERE c.index_run_id = f.index_run_id AND c.file_id = f.id), ''),
		       COALESCE((SELECT group_concat(source || ':' || n || ':' || s, ',') FROM (
		           SELECT source, count(*) n, total(id) s FROM edges_v
		            WHERE index_run_id = f.index_run_id AND evidence_file = f.path
		            GROUP BY source ORDER BY source)), ''),
		       (SELECT count(*) || ':' || total(src_id + dst_id + evidence_line) FROM edge_withdrawals
		         WHERE index_run_id = f.index_run_id AND evidence_file = f.path),
		       COALESCE((SELECT group_concat(resolution || ':' || resolution_source || ':' || prior_resolution || ':' || n || ':' || s, ',') FROM (
		           SELECT resolution, resolution_source, prior_resolution, count(*) n, total(COALESCE(resolved_symbol_id, 0)) s
		             FROM symbol_references WHERE file_id = f.id
		            GROUP BY 1, 2, 3 ORDER BY 1, 2, 3)), '')
		  FROM files f
		 WHERE f.index_run_id = ?
		   AND f.language IN (SELECT value FROM json_each(?))
		   AND (? IN ('', '.') OR f.path LIKE ? || '/%' ESCAPE '\')
		 ORDER BY f.path`

// The digest is recorded in the index and compared on later runs, so the
// statement that computes it may get faster but may not change its value.
func TestCompilerProofDigestValueIsTheRecordedOne(t *testing.T) {
	ctx := context.Background()
	r, runID := proofFixture(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := r.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Edges of two sources in a file of the run, one edge stored by path (its
	// file is not in the run), and a withdrawal.
	for i, src := range []string{"compiler", "resolver", "compiler"} {
		exec(`INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source)
		      SELECT index_run_id, id, id, 'calls', 'high', 'web/a.ts', ?, 1, ? FROM symbols WHERE name = 'hello'`, 5+i, src)
	}
	exec(`INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source)
	      SELECT index_run_id, id, id, 'calls', 'high', 'web/gone.ts', 2, 1, 'resolver' FROM symbols WHERE name = 'hello'`)
	exec(`INSERT INTO edge_withdrawals (index_run_id, evidence_file, evidence_line, src_id, dst_id, kind, confidence, source, reason)
	      SELECT index_run_id, 'web/a.ts', 9, id, id, 'calls', 'medium', 'resolver', 'test' FROM symbols WHERE name = 'hello'`)
	for _, c := range []struct {
		dir   string
		langs []string
	}{{"web", []string{"typescript", "javascript"}}, {".", []string{"typescript", "python"}}, {"", nil}} {
		got, err := r.CompilerProofDigest(ctx, runID, c.dir, c.langs)
		if err != nil {
			t.Fatal(err)
		}
		langs, _ := json.Marshal(c.langs)
		if c.langs == nil {
			langs = []byte("[]")
		}
		rows, err := r.db.QueryContext(ctx, legacyProofDigestSQL, runID, string(langs), c.dir, c.dir)
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.New()
		for rows.Next() {
			var f [6]string
			if err := rows.Scan(&f[0], &f[1], &f[2], &f[3], &f[4], &f[5]); err != nil {
				t.Fatal(err)
			}
			_, _ = h.Write([]byte(strings.Join(f[:], "\x00") + "\n"))
		}
		_ = rows.Close()
		if want := hex.EncodeToString(h.Sum(nil)); got != want {
			t.Errorf("dir %q langs %v: digest = %s, the edges_v statement gives %s", c.dir, c.langs, got, want)
		}
	}
}

// Reading a file's edges must not read the run's: the edges_v form searched
// edges by run alone for every file (168 of resolve's 200 s on prometheus).
func TestCompilerProofDigestReadsEdgesByFile(t *testing.T) {
	ctx := context.Background()
	r, runID := proofFixture(t)
	rows, err := r.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+compilerProofDigestSQL, runID, "[]", ".", ".")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	edges := 0
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(detail, " e ") {
			continue
		}
		edges++
		if !strings.Contains(detail, "evidence_file_id=?") && !strings.Contains(detail, "evidence_path=?") {
			t.Errorf("edges are not reached by file: %s", detail)
		}
	}
	if edges != 2 {
		t.Errorf("plan reads edges %d times, want 2 (by file id, by path)", edges)
	}
}

// CompilerCoverageFiles lists exactly the files CompilerCoverage counts, with
// the same ones checked, in every language: `indexers list` counts the first
// per project where `status` prints the second.
func TestCompilerCoverageFilesAddUpToCompilerCoverage(t *testing.T) {
	ctx := context.Background()
	r, runID := proofFixture(t)
	if _, err := r.RecordCompilerCoverage(ctx, runID, "scip-python", []string{"b.py"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.ExecContext(ctx, `INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source, detail)
	      SELECT s.index_run_id, s.id, s.id, 'calls', 'exact', f.path, 5, 1, 'compiler', 'proved-by-test'
	        FROM symbols s JOIN files f ON f.id = s.file_id WHERE f.language = 'go' LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	langs, err := r.CompilerCoverage(ctx, runID, "proved-by-test")
	if err != nil {
		t.Fatal(err)
	}
	files, err := r.CompilerCoverageFiles(ctx, runID, "proved-by-test")
	if err != nil {
		t.Fatal(err)
	}
	type count struct{ files, checked int64 }
	want, got := map[string]count{}, map[string]count{}
	checked := int64(0)
	for _, l := range langs {
		want[l.Language] = count{l.Files, l.Checked}
		checked += l.Checked
	}
	for _, f := range files {
		c := got[f.Language]
		c.files++
		if f.Checked {
			c.checked++
		}
		got[f.Language] = c
	}
	if checked == 0 || !maps.Equal(got, want) {
		t.Errorf("per file %v, per language %v: want them equal, with some file checked", got, want)
	}
}
