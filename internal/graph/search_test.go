package graph

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func toRecords(edges []tedge) []EdgeRecord {
	out := make([]EdgeRecord, 0, len(edges))
	for _, ed := range edges {
		out = append(out, EdgeRecord{SrcID: ed.src, DstID: ed.dst, Kind: ed.kind, Confidence: ed.conf})
	}
	return out
}

// A shallow guess must not take the last slot from a deeper proof: with room
// for four nodes, the exact chain 1->2->3->4 (costs 1, 2, 3) wins over five
// low edges out of the root (cost 13 each).
func TestTraverseNodeCapKeepsTheCheapestNodes(t *testing.T) {
	ctx := context.Background()
	edges := []tedge{
		e(1, 2).withConf(model.ConfidenceExact),
		e(2, 3).withConf(model.ConfidenceExact),
		e(3, 4).withConf(model.ConfidenceExact),
	}
	for id := int64(10); id < 15; id++ {
		edges = append(edges, e(1, id).withConf(model.ConfidenceLow))
	}
	q := Query{Roots: []int64{1}, Direction: Outgoing, MaxDepth: 3, MaxNodes: 4}
	check := func(t *testing.T, res Result) {
		t.Helper()
		if got, want := ids(res.Nodes), []int64{1, 2, 3, 4}; !equalIDs(got, want) {
			t.Fatalf("nodes = %v, want %v: the node cap dropped a proven path behind shallow guesses", got, want)
		}
		if !res.Truncated || !strings.Contains(res.TruncatedReason, "node limit 4") {
			t.Fatalf("truncated = %v, reason = %q; want the node limit named", res.Truncated, res.TruncatedReason)
		}
	}
	t.Run("sql", func(t *testing.T) {
		res, err := build(t, edges).Traverse(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		check(t, res)
	})
	t.Run("csr", func(t *testing.T) {
		c, err := NewCSRGraph(1, toRecords(edges))
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.Traverse(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		check(t, res)
	})
}

// Node 5 is one low hop from the root and three exact hops away. It is
// reported at depth 1 (fewest hops) with its cheapest route's confidence
// (exact, cost 3), and the walk still continues from it at depth 1, so 6,
// which the cheap route could only reach at depth 4, is found at depth 2.
func TestTraverseCheapestRouteAndFewestHops(t *testing.T) {
	g := build(t, []tedge{
		e(1, 5).withConf(model.ConfidenceLow),
		e(1, 2).withConf(model.ConfidenceExact),
		e(2, 3).withConf(model.ConfidenceExact),
		e(3, 5).withConf(model.ConfidenceExact),
		e(5, 6).withConf(model.ConfidenceExact),
	})
	res, err := g.Traverse(context.Background(), Query{
		Roots: []int64{1}, Direction: Outgoing, MaxDepth: 3, MaxNodes: 100, singleFloor: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	n5 := nodeByID(t, res, 5)
	if n5.Depth != 1 || n5.Confidence != model.ConfidenceExact || n5.cost != 3 {
		t.Fatalf("node 5 = depth %d, %s, cost %d; want depth 1, exact, cost 3", n5.Depth, n5.Confidence, n5.cost)
	}
	n6 := nodeByID(t, res, 6)
	if n6.Depth != 2 || n6.Confidence != model.ConfidenceLow || n6.cost != 14 {
		t.Fatalf("node 6 = depth %d, %s, cost %d; want depth 2, low, cost 14", n6.Depth, n6.Confidence, n6.cost)
	}
}

// The SQL and CSR traversals run the same search, so they agree node for node
// in every direction and under every cap.
func TestTraverseSQLAndCSRAgree(t *testing.T) {
	ctx := context.Background()
	confs := []model.Confidence{model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow}
	seen := map[[2]int64]bool{}
	var edges []tedge
	for i := int64(1); i <= 60; i++ {
		for k := int64(1); k <= 3; k++ {
			dst := (i*7+k*11)%60 + 1
			if dst == i || seen[[2]int64{i, dst}] {
				continue
			}
			seen[[2]int64{i, dst}] = true
			edges = append(edges, e(i, dst).withConf(confs[(i+k)%4]))
		}
	}
	g := build(t, edges)
	c, err := NewCSRGraph(1, toRecords(edges))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []Direction{Outgoing, Incoming, Both} {
		for _, maxNodes := range []int{5, 17, 1000} {
			q := Query{Roots: []int64{1, 30}, Direction: dir, MaxDepth: 4, MaxNodes: maxNodes, singleFloor: true}
			a, err := g.Traverse(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			b, err := c.Traverse(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			if a.Truncated != b.Truncated || a.TruncatedReason != b.TruncatedReason {
				t.Errorf("dir %v cap %d: sql truncated %v %q, csr %v %q", dir, maxNodes, a.Truncated, a.TruncatedReason, b.Truncated, b.TruncatedReason)
			}
			if len(a.Nodes) != len(b.Nodes) {
				t.Fatalf("dir %v cap %d: sql %d nodes, csr %d", dir, maxNodes, len(a.Nodes), len(b.Nodes))
			}
			for i := range a.Nodes {
				x, y := a.Nodes[i], b.Nodes[i]
				if x.SymbolID != y.SymbolID || x.Depth != y.Depth || x.Via != y.Via || x.Confidence != y.Confidence || x.cost != y.cost {
					t.Errorf("dir %v cap %d node %d: sql %+v (cost %d), csr %+v (cost %d)", dir, maxNodes, i, x, x.cost, y, y.cost)
				}
			}
		}
	}
}
