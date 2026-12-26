package registry

import (
	"context"
	"strings"
	"testing"
)

// TestWithdrawSCIPEdgesTakesOnlyAnImportsEdges: an id that is not an edge a
// SCIP import wrote is passed over, whoever names it.
func TestWithdrawSCIPEdgesTakesOnlyAnImportsEdges(t *testing.T) {
	ctx := context.Background()
	for detail, want := range map[string]int{
		"scip: scip-typescript 1.0":                       1,
		EditedDetail("scip: scip-typescript 1.0", "b.go"): 1,
		GoTypesDetail:   0,
		"lsp: tsserver": 0,
	} {
		r, runID, _, has := retractFixture(t, detail)
		var ids []int64
		rows, err := r.db.QueryContext(ctx, `SELECT id FROM edges_v WHERE evidence_file = 'b.go'`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		_ = rows.Close()
		n, files, err := r.WithdrawSCIPEdges(ctx, runID, append(ids, 1<<40))
		if err != nil {
			t.Fatal(err)
		}
		if n != want || len(files) != want || has("b.go") != (want == 0) || !has("a.go") || !has("c.go") {
			t.Errorf("%s: withdrew %d edges of %d files, b.go's left: %v; want %d", detail, n, len(files), has("b.go"), want)
		}
	}
}

// TestWithdrawingSCIPEdgesReadsNoWholeTable: the run's SCIP edges are read
// once through the compiler's index, and a withdrawal from its own few rows.
func TestWithdrawingSCIPEdgesReadsNoWholeTable(t *testing.T) {
	ctx := context.Background()
	r, runID, _, _ := retractFixture(t, "scip: scip-typescript 1.0")
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range unprovenTableSQL {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		q    string
		args []any
	}{
		"list":       {scipEdgesSQL, []any{runID}},
		"select":     {unprovenSelectSQL, []any{runID, "[1,2]"}},
		"forget":     {unprovenForgetSQL, []any{runID}},
		"restore":    {unprovenRestoreSQL, nil},
		"delete":     {unprovenDeleteSQL, nil},
		"references": {unprovenReferencesSQL, nil},
	} {
		plan := compilerPlanOf(t, tx, c.q, c.args...)
		for _, line := range strings.Split(plan, "\n") {
			if strings.HasPrefix(line, "SCAN") && !strings.Contains(line, "unproven_edge") && !strings.Contains(line, "SCAN u") && !strings.Contains(line, "SCAN j") {
				t.Errorf("%s reads a whole table:\n%s", name, plan)
			}
		}
		t.Logf("%s:\n%s", name, plan)
	}
}
