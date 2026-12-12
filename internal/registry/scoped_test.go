package registry

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// contradictedFixture builds a run where every file has, on line 3, a
// heuristic CALLS edge to a wrong `run`, a compiler CALLS edge to the right
// `run`, one reference bound to the wrong one, and compiler coverage.
func contradictedFixture(t *testing.T, files []string) (*Registry, int64) {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	stmts := []string{`INSERT INTO index_runs(id, status, committed, started_unix) VALUES(1,'ready',1,0)`}
	for i, p := range files {
		f, caller, wrong, right := i+1, 10*(i+1)+1, 10*(i+1)+2, 10*(i+1)+3
		stmts = append(stmts,
			fmt.Sprintf(`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(%d,1,'%s','typescript','h%d')`, f, p, f),
			fmt.Sprintf(`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source) VALUES(%d,1,%d,'function','caller','%s.caller','high','source_code')`, caller, f, p),
			fmt.Sprintf(`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source) VALUES(%d,1,%d,'function','run','%s.Wrong.run','high','source_code')`, wrong, f, p),
			fmt.Sprintf(`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source) VALUES(%d,1,%d,'function','run','%s.Right.run','high','source_code')`, right, f, p),
			fmt.Sprintf(`INSERT INTO edges_v(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source) VALUES(1,%d,%d,'CALLS','high','%s',3,'source_code')`, caller, wrong, p),
			fmt.Sprintf(`INSERT INTO edges_v(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source) VALUES(1,%d,%d,'CALLS','exact','%s',3,'compiler')`, caller, right, p),
			fmt.Sprintf(`INSERT INTO symbol_references(index_run_id, file_id, name, kind, start_line, resolution, resolved_symbol_id) VALUES(1,%d,'run','reference.call',3,'resolved',%d)`, f, wrong),
			fmt.Sprintf(`INSERT INTO compiler_coverage(index_run_id, file_id, tool) VALUES(1,%d,'scip-typescript')`, f),
		)
	}
	for _, s := range stmts {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatalf("seed: %v\n%s", err, s)
		}
	}
	return New(db), 1
}

func heuristicCallsIn(t *testing.T, reg *Registry, runID int64, path string) int {
	t.Helper()
	var n int
	if err := reg.db.QueryRowContext(context.Background(), `
		SELECT count(*) FROM edges_v WHERE index_run_id=? AND evidence_file=? AND source<>'compiler' AND kind='CALLS'`,
		runID, path).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func edgeDump(t *testing.T, reg *Registry, runID int64) string {
	t.Helper()
	ctx := context.Background()
	var lines []string
	rows, err := reg.db.QueryContext(ctx, `
		SELECT e.evidence_file, e.evidence_line, s.fqn, d.fqn, e.kind, e.source
		  FROM edges_v e JOIN symbols s ON s.id=e.src_id JOIN symbols d ON d.id=e.dst_id
		 WHERE e.index_run_id=?`, runID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var f, src, dst, kind, source string
		var line int
		if err := rows.Scan(&f, &line, &src, &dst, &kind, &source); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, fmt.Sprintf("%s:%d %s->%s %s %s", f, line, src, dst, kind, source))
	}
	_ = rows.Close()
	rows, err = reg.db.QueryContext(ctx, `
		SELECT f.path, r.start_line, r.name, r.resolution, r.resolution_source, COALESCE(d.fqn,'')
		  FROM symbol_references r JOIN files f ON f.id=r.file_id LEFT JOIN symbols d ON d.id=r.resolved_symbol_id
		 WHERE r.index_run_id=?`, runID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var f, name, res, src, dst string
		var line int
		if err := rows.Scan(&f, &line, &name, &res, &src, &dst); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, fmt.Sprintf("ref %s:%d %s %s %s %s", f, line, name, res, src, dst))
	}
	_ = rows.Close()
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func coveredPaths(t *testing.T, reg *Registry, runID int64) []string {
	t.Helper()
	rows, err := reg.db.QueryContext(context.Background(), `
		SELECT f.path FROM compiler_coverage c JOIN files f ON f.id=c.file_id WHERE c.index_run_id=? ORDER BY 1`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

// The scoped methods change exactly what the whole-run ones change, but only
// in the files named.
func TestScopedWithdrawTouchesOnlyTheNamedFiles(t *testing.T) {
	ctx := context.Background()
	reg, runID := contradictedFixture(t, []string{"a.ts", "b.ts"})

	w, rb, err := reg.WithdrawContradictedCallsIn(ctx, runID, []string{"a.ts"})
	if err != nil {
		t.Fatal(err)
	}
	if w != 1 || rb != 1 {
		t.Fatalf("withdrawn=%d rebound=%d, want 1,1", w, rb)
	}
	if n := heuristicCallsIn(t, reg, runID, "b.ts"); n != 1 {
		t.Fatalf("b.ts lost its heuristic edge to a call scoped to a.ts: %d", n)
	}
	w, rb, err = reg.WithdrawContradictedCalls(ctx, runID)
	if err != nil || w != 1 || rb != 1 {
		t.Fatalf("whole run after scoped: %d %d %v (want the other file only)", w, rb, err)
	}
}

func TestScopedWithdrawEqualsWholeRun(t *testing.T) {
	ctx := context.Background()
	regA, runA := contradictedFixture(t, []string{"a.ts", "b.ts"})
	regB, runB := contradictedFixture(t, []string{"a.ts", "b.ts"})
	if _, _, err := regA.WithdrawContradictedCalls(ctx, runA); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"a.ts", "b.ts"} {
		if _, _, err := regB.WithdrawContradictedCallsIn(ctx, runB, []string{f}); err != nil {
			t.Fatal(err)
		}
	}
	if a, b := edgeDump(t, regA, runA), edgeDump(t, regB, runB); a != b {
		t.Fatalf("scoped != whole run\nwhole:\n%s\nscoped:\n%s", a, b)
	}
}

func TestClearCompilerProofInAndPruneFileCallersIn(t *testing.T) {
	ctx := context.Background()
	reg, runID := contradictedFixture(t, []string{"a.ts", "b.ts"})
	if err := reg.ClearCompilerProofIn(ctx, runID, []string{"a.ts"}); err != nil {
		t.Fatal(err)
	}
	cov := coveredPaths(t, reg, runID)
	if len(cov) != 1 || cov[0] != "b.ts" {
		t.Fatalf("coverage after scoped clear = %v", cov)
	}
	if _, err := reg.PruneFileCallersIn(ctx, runID, []string{"a.ts"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.ClearCompilerProofIn(ctx, runID, nil); err != nil {
		t.Fatalf("an empty scope must be a no-op, got %v", err)
	}
	if got := coveredPaths(t, reg, runID); len(got) != 1 {
		t.Fatalf("an empty scope cleared coverage: %v", got)
	}
}

// A scoped clear puts back what the resolver said about a reference a ruling
// unbound, as the whole-run clear does.
func TestClearCompilerProofInRestoresRuledOutReferences(t *testing.T) {
	ctx := context.Background()
	reg, runID := contradictedFixture(t, []string{"a.ts", "b.ts"})
	if _, err := reg.db.ExecContext(ctx, `
		UPDATE symbol_references SET prior_resolution='resolved', resolution='unresolved', resolution_source=?`,
		ResolutionSourceRuledOut); err != nil {
		t.Fatal(err)
	}
	if err := reg.ClearCompilerProofIn(ctx, runID, []string{"a.ts"}); err != nil {
		t.Fatal(err)
	}
	var res, src string
	if err := reg.db.QueryRowContext(ctx, `
		SELECT r.resolution, r.resolution_source FROM symbol_references r JOIN files f ON f.id=r.file_id WHERE f.path='a.ts'`).Scan(&res, &src); err != nil {
		t.Fatal(err)
	}
	if res != "pending" || src != "" {
		t.Fatalf("a.ts reference = %q/%q, want pending/''", res, src)
	}
	if err := reg.db.QueryRowContext(ctx, `
		SELECT r.resolution_source FROM symbol_references r JOIN files f ON f.id=r.file_id WHERE f.path='b.ts'`).Scan(&src); err != nil || src != ResolutionSourceRuledOut {
		t.Fatalf("b.ts reference mark = %q, %v; must be untouched", src, err)
	}
}
