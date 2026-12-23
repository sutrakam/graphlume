package registry

import (
	"context"
	"testing"
)

// TestQueryGraphReadsEdgesView: since edges hold kind, source and evidence
// file as ids, the graph tool's named columns come from edges_v. A query an
// agent writes against it must run through the guard.
func TestQueryGraphReadsEdgesView(t *testing.T) {
	reg, _ := newTestRegistry(t)
	res, err := reg.QueryGraph(context.Background(),
		"SELECT e.kind, e.source, e.evidence_file FROM edges_v e WHERE e.kind = 'CALLS'", 10)
	if err != nil {
		t.Fatalf("query on edges_v: %v", err)
	}
	want := []string{"kind", "source", "evidence_file"}
	if len(res.Columns) != len(want) {
		t.Fatalf("columns = %v, want %v", res.Columns, want)
	}
	for i, c := range want {
		if res.Columns[i] != c {
			t.Fatalf("columns = %v, want %v", res.Columns, want)
		}
	}
}
