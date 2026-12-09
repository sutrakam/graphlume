package registry

import (
	"context"
	"testing"
)

type withdrawal struct {
	file               string
	line               int64
	src, dst           int64
	kind, conf, source string
	reason             string
}

func withdrawals(t *testing.T, reg *Registry) []withdrawal {
	t.Helper()
	rows, err := reg.db.QueryContext(context.Background(), `
		SELECT evidence_file, evidence_line, src_id, dst_id, kind, confidence, source, reason
		  FROM edge_withdrawals WHERE index_run_id = 1 ORDER BY evidence_line, dst_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []withdrawal
	for rows.Next() {
		var w withdrawal
		if err := rows.Scan(&w.file, &w.line, &w.src, &w.dst, &w.kind, &w.conf, &w.source, &w.reason); err != nil {
			t.Fatal(err)
		}
		out = append(out, w)
	}
	return out
}

func edgeAt(t *testing.T, reg *Registry, line int) int64 {
	t.Helper()
	var id int64
	if err := reg.db.QueryRowContext(context.Background(),
		`SELECT id FROM edges_v WHERE index_run_id = 1 AND evidence_file = 'pkg/a.go' AND evidence_line = ? AND source = 'source_code'`,
		line).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// DeleteEdges is how proof.withdraw and the SCIP importer remove an edge a
// compiler proved false. The resolver's claim must outlive the row: it is
// what `accuracy` scores as a false positive.
func TestDeleteEdgesRecordsTheResolversClaim(t *testing.T) {
	reg := seedAdjudication(t, true)
	if _, err := reg.DeleteEdges(context.Background(), []int64{edgeAt(t, reg, 106)}); err != nil {
		t.Fatal(err)
	}
	got := withdrawals(t, reg)
	want := withdrawal{"pkg/a.go", 106, 1, 3, "CALLS", "high", "source_code", "compiler-proved-false"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("withdrawals = %+v, want [%+v]", got, want)
	}
}

// DeleteEdges runs its two statements prepared once for the whole list. Every
// edge named is deleted and its claim recorded once; an id named twice or not
// present deletes nothing more, and the count is of rows that went.
func TestDeleteEdgesOverAListWithRepeatsAndStrangers(t *testing.T) {
	reg := seedAdjudication(t, true)
	ids := []int64{edgeAt(t, reg, 101), edgeAt(t, reg, 102), edgeAt(t, reg, 106)}
	list := []int64{ids[0], ids[1], ids[0], 1 << 40, ids[2]}
	n, err := reg.DeleteEdges(context.Background(), list)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("DeleteEdges deleted %d, want 3", n)
	}
	var left int
	if err := reg.db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM edges_v WHERE id IN (?, ?, ?)`, ids[0], ids[1], ids[2]).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("%d of the deleted edges are still there", left)
	}
	got := withdrawals(t, reg)
	want := []withdrawal{
		{"pkg/a.go", 101, 1, 2, "CALLS", "high", "source_code", "compiler-proved-false"},
		{"pkg/a.go", 102, 1, 2, "CALLS", "high", "source_code", "compiler-proved-false"},
		{"pkg/a.go", 106, 1, 3, "CALLS", "high", "source_code", "compiler-proved-false"},
	}
	if len(got) != len(want) {
		t.Fatalf("withdrawals = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("withdrawals = %+v, want %+v", got, want)
		}
	}
}

// WithdrawContradictedCalls records the same, with its own reason.
func TestWithdrawContradictedCallsRecordsTheResolversClaim(t *testing.T) {
	reg := seedAdjudication(t, true)
	ctx := context.Background()
	for _, s := range []string{
		`INSERT INTO compiler_coverage(index_run_id, file_id, tool) VALUES(1, 1, 'scip-go')`,
		`INSERT INTO edges_v(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source)
		 VALUES(1, 1, 2, 'CALLS', 'exact', 'pkg/a.go', 106, 'compiler')`,
	} {
		if _, err := reg.db.ExecContext(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	n, _, err := reg.WithdrawContradictedCalls(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("withdrew %d edges, want 1 (line 106)", n)
	}
	got := withdrawals(t, reg)
	want := withdrawal{"pkg/a.go", 106, 1, 3, "CALLS", "high", "source_code", "compiler-contradicted"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("withdrawals = %+v, want [%+v]", got, want)
	}
}
