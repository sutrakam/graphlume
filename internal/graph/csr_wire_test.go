package graph

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestWithCSRMatchesSQLTraverse pins that routing Graph.Traverse through the
// CSR snapshot answers exactly as the SQL path does, for both directions and a
// confidence floor, so enabling WithCSR in serve and ui changes latency only.
func TestWithCSRMatchesSQLTraverse(t *testing.T) {
	sqlGraph := build(t, []tedge{
		e(1, 2),
		e(1, 3).withConf(model.ConfidenceMedium),
		e(2, 4),
		e(3, 4).withConf(model.ConfidenceLow),
		e(4, 5),
		e(5, 1),
	})
	csrGraph := New(sqlGraph.db, WithCSR())

	queries := map[string]Query{
		"outgoing":      {Roots: []int64{1}, Direction: Outgoing, MaxDepth: 4},
		"incoming":      {Roots: []int64{5}, Direction: Incoming, MaxDepth: 4},
		"min high":      {Roots: []int64{1}, Direction: Outgoing, MinConfidence: model.ConfidenceHigh, MaxDepth: 4},
		"depth limited": {Roots: []int64{1}, Direction: Outgoing, MaxDepth: 1},
		"node cap":      {Roots: []int64{1}, Direction: Outgoing, MaxDepth: 4, MaxNodes: 3},
		"seeding cap":   {Roots: []int64{1, 2, 3}, Direction: Outgoing, MaxDepth: 4, MaxNodes: 2},
	}
	for name, q := range queries {
		t.Run(name, func(t *testing.T) {
			want, err := sqlGraph.Traverse(context.Background(), q)
			if err != nil {
				t.Fatalf("sql traverse: %v", err)
			}
			got, err := csrGraph.Traverse(context.Background(), q)
			if err != nil {
				t.Fatalf("csr traverse: %v", err)
			}
			if !reflect.DeepEqual(ids(got.Nodes), ids(want.Nodes)) {
				t.Fatalf("node ids = %v, want %v", ids(got.Nodes), ids(want.Nodes))
			}
			for _, w := range want.Nodes {
				g := nodeByID(t, got, w.SymbolID)
				if g.Depth != w.Depth || g.Confidence != w.Confidence {
					t.Errorf("node %d = depth %d conf %v, want depth %d conf %v",
						w.SymbolID, g.Depth, g.Confidence, w.Depth, w.Confidence)
				}
			}
			if got.Truncated != want.Truncated {
				t.Errorf("Truncated = %v, want %v", got.Truncated, want.Truncated)
			}
			if got.TruncatedReason != want.TruncatedReason {
				t.Errorf("TruncatedReason = %q, want %q", got.TruncatedReason, want.TruncatedReason)
			}
		})
	}
}

// TestCSRSeesEdgesWrittenInPlace: the snapshot was kept for the run's life on
// the belief that a committed run's edges never change, but resolve and
// incremental indexing write them in place. A long-running server then
// answered impact and paths from the edges it loaded at start. A pass that
// changes edges moves the run's mutation sequence, and the snapshot follows.
func TestCSRSeesEdgesWrittenInPlace(t *testing.T) {
	sqlGraph := build(t, []tedge{e(1, 2), e(3, 4)})
	csrGraph := New(sqlGraph.db, WithCSR())
	ctx := context.Background()
	q := Query{Roots: []int64{1}, Direction: Outgoing, MaxDepth: 4}

	before, err := csrGraph.Traverse(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(before.Nodes); !reflect.DeepEqual(got, []int64{1, 2}) {
		t.Fatalf("before: %v", got)
	}
	runID, err := sqlGraph.run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	insertEdges(t, sqlGraph.db, runID, []tedge{e(2, 3)})
	if _, err := sqlGraph.db.ExecContext(ctx, `UPDATE index_runs SET mutation_seq = mutation_seq + 1 WHERE id = ?`, runID); err != nil {
		t.Fatal(err)
	}
	after, err := csrGraph.Traverse(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(after.Nodes); !reflect.DeepEqual(got, []int64{1, 2, 3, 4}) {
		t.Fatalf("after an in-place edge: %v, want 1 2 3 4 (the snapshot is stale)", got)
	}
}

// TestTraverseNotBlockedByCSRBuild: while the update pass builds the next
// CSR generation (Graph.Advance), a traversal asking for the run's newest
// sequence is answered at once from the published generation, and sees the
// new edges once the build is swapped in.
func TestTraverseNotBlockedByCSRBuild(t *testing.T) {
	sqlGraph := build(t, []tedge{e(1, 2), e(3, 4)})
	csrGraph := New(sqlGraph.db, WithCSR())
	ctx := context.Background()
	q := Query{Roots: []int64{1}, Direction: Outgoing, MaxDepth: 4}
	if _, err := csrGraph.Traverse(ctx, q); err != nil {
		t.Fatal(err)
	}
	runID, err := sqlGraph.run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	insertEdges(t, sqlGraph.db, runID, []tedge{e(2, 3)})
	if _, err := sqlGraph.db.ExecContext(ctx, `UPDATE index_runs SET mutation_seq = mutation_seq + 1 WHERE id = ?`, runID); err != nil {
		t.Fatal(err)
	}

	gate, started := make(chan struct{}), make(chan struct{}, 1)
	csrGraph.csrBuildHook = func() {
		started <- struct{}{}
		<-gate
	}
	advanced := make(chan error, 1)
	go func() { advanced <- csrGraph.Advance(ctx) }()
	<-started

	read := make(chan []int64, 1)
	go func() {
		r, err := csrGraph.Traverse(ctx, q)
		if err != nil {
			t.Error(err)
		}
		read <- ids(r.Nodes)
	}()
	select {
	case got := <-read:
		if !reflect.DeepEqual(got, []int64{1, 2}) {
			t.Fatalf("during the build: %v, want generation N's 1 2", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a traversal was blocked by the build of the next CSR generation")
	}

	close(gate)
	if err := <-advanced; err != nil {
		t.Fatal(err)
	}
	after, err := csrGraph.Traverse(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(after.Nodes); !reflect.DeepEqual(got, []int64{1, 2, 3, 4}) {
		t.Fatalf("after the swap: %v, want 1 2 3 4", got)
	}
}
