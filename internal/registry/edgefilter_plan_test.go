package registry

import (
	"context"
	"strings"
	"testing"
)

// TestEdgeFilterSearchesTheKindIndex: a kind filter is a search of
// idx_edges_dst on dst_id and kind_id, not a read of every edge at the
// symbol.
func TestEdgeFilterSearchesTheKindIndex(t *testing.T) {
	r, f := newAnswersFixture(t)
	ctx := context.Background()
	a := f.sym("a.go", "go", "a", "function", 1, 2, 0)
	b := f.sym("b.go", "go", "b", "function", 1, 2, 0)
	f.edge(a, b, "CALLS", "high", "a.go", 1)
	tail, targs := edgeFilterSQL(EdgeFilter{Kinds: []string{"CALLS"}}, nil)
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	plan := compilerPlanOf(t, tx, `SELECT COUNT(*) FROM edges e WHERE e.index_run_id = ? AND e.dst_id = ?`+tail,
		append([]any{f.run, b}, targs...)...)
	if !strings.Contains(plan, "idx_edges_dst (dst_id=? AND kind_id=?") {
		t.Errorf("the kind filter does not search idx_edges_dst on kind_id:\n%s", plan)
	}
}
