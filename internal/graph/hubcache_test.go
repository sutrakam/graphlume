package graph

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestHubPercentileFollowsInPlaceEdgeWrites: the SQL walk memoised the
// percentile-derived limit by run id alone, but a committed run's edges are
// rewritten in place (scip import, resolve, incremental index), so a
// long-lived Graph kept pruning at a limit the run no longer has. The memo now
// follows the run's mutation_seq.
func TestHubPercentileFollowsInPlaceEdgeWrites(t *testing.T) {
	ctx := context.Background()
	// Root 1 reaches node 2, which has 60 out-edges. With only two sources
	// the p99 limit is the floor (50), so node 2 is a hub.
	var edges []tedge
	edges = append(edges, e(1, 2))
	for i := int64(0); i < 60; i++ {
		edges = append(edges, e(2, 1000+i))
	}
	var later []int64
	for src := int64(10); src < 20; src++ {
		later = append(later, src)
		for i := int64(0); i < 100; i++ {
			later = append(later, 5000+src*100+i)
		}
	}
	g := build(t, edges, later...)
	q := Query{
		Roots: []int64{1}, Direction: Outgoing, MaxDepth: 2, MaxNodes: 10_000,
		MinConfidence: model.ConfidenceLow, HubPercentile: 0.99,
	}

	before, err := g.Traverse(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.PrunedHubs) != 1 || before.PrunedHubs[0].SymbolID != 2 {
		t.Fatalf("before: PrunedHubs = %+v, want node 2", before.PrunedHubs)
	}

	// Ten sources of degree 100 written in place raise p99 to 100, above
	// node 2's 60.
	runID, err := g.run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var more []tedge
	for src := int64(10); src < 20; src++ {
		for i := int64(0); i < 100; i++ {
			more = append(more, e(src, 5000+src*100+i))
		}
	}
	insertEdges(t, g.db, runID, more)
	if _, err := g.db.ExecContext(ctx, `UPDATE index_runs SET mutation_seq = mutation_seq + 1 WHERE id = ?`, runID); err != nil {
		t.Fatal(err)
	}

	after, err := g.Traverse(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.PrunedHubs) != 0 {
		t.Fatalf("after an in-place write: PrunedHubs = %+v, want none (the memoised limit is stale)", after.PrunedHubs)
	}
}
