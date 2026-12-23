package store

import (
	"context"
	"testing"
)

// The withdrawal record survives the edge it describes and goes with the run.
func TestEdgeWithdrawalsTableCascadesWithItsRun(t *testing.T) {
	ctx := context.Background()
	db, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if !tableExists(t, db, "edge_withdrawals") {
		t.Fatal("edge_withdrawals is missing after migrating")
	}
	for _, s := range []string{
		`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'ready', 0)`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1, 1, 'a.go', 'go', 'h')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source)
		 VALUES(1, 1, 1, 'function', 'A', 'a.go:A', 'high', 'source_code'),
		       (2, 1, 1, 'function', 'B', 'a.go:B', 'high', 'source_code')`,
		`INSERT INTO edge_withdrawals(index_run_id, evidence_file, evidence_line, src_id, dst_id, kind,
		                              confidence, source, reason, withdrawn_unix)
		 VALUES(1, 'a.go', 3, 1, 2, 'CALLS', 'high', 'source_code', 'compiler-proved-false', 1)`,
		`DELETE FROM index_runs WHERE id = 1`,
	} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatalf("%.60q: %v", s, err)
		}
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM edge_withdrawals`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d withdrawal row(s) outlived their run", n)
	}
}
