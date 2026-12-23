package store

import (
	"database/sql"
	"testing"
)

func TestCommittedEdgesNamesEndsByPathAndFQN(t *testing.T) {
	db := digestFixture(t, func(tx *sql.Tx) {
		old := mustExec(t, tx, `INSERT INTO index_runs (status, committed, started_unix) VALUES ('ready', 0, 1)`)
		run := mustExec(t, tx, `INSERT INTO index_runs (status, committed, started_unix) VALUES ('ready', 1, 2)`)
		for _, r := range []int64{old, run} {
			a := mustExec(t, tx, `INSERT INTO files (index_run_id, path, language, content_hash) VALUES (?, 'a.go', 'go', 'h')`, r)
			b := mustExec(t, tx, `INSERT INTO files (index_run_id, path, language, content_hash) VALUES (?, 'b.py', 'python', 'h')`, r)
			sa := mustExec(t, tx, `INSERT INTO symbols (index_run_id, file_id, kind, name, fqn, confidence, source) VALUES (?, ?, 'function', 'A', 'pkg.A', 'high', 'parse')`, r, a)
			sb := mustExec(t, tx, `INSERT INTO symbols (index_run_id, file_id, kind, name, fqn, confidence, source) VALUES (?, ?, 'function', 'B', 'mod.B', 'high', 'parse')`, r, b)
			mustExec(t, tx, `INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, evidence_line, source) VALUES (?, ?, ?, 'CALLS', 'low', 7, 'heuristic')`, r, sa, sb)
			mustExec(t, tx, `INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, evidence_line, source) VALUES (?, ?, ?, 'CALLS', 'exact', 9, 'compiler')`, r, sb, sa)
		}
	})
	got, err := CommittedEdges(t.Context(), db.DB)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want the committed run's 2 edges, got %d: %+v", len(got), got)
	}
	e := got[0]
	if e.Src.Key() != "a.go::pkg.A" || e.Dst.Key() != "b.py::mod.B" || e.Src.Language != "go" || e.Dst.Name != "B" || e.Line != 7 || e.CompilerOnly() {
		t.Fatalf("first edge: %+v", e)
	}
	if !got[1].CompilerOnly() {
		t.Fatalf("a compiler-inserted edge is compiler-only: %+v", got[1])
	}
}
