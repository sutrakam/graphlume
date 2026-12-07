package graph

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// 1 -low-> 4, and 1 -exact-> 2 -exact-> 3 -exact-> 4.
func floorFixture(t *testing.T) *Graph {
	return build(t, []tedge{
		e(1, 4).withConf(model.ConfidenceLow),
		e(1, 2).withConf(model.ConfidenceExact),
		e(2, 3).withConf(model.ConfidenceExact),
		e(3, 4).withConf(model.ConfidenceExact),
	})
}

func TestFloorPassesReportTheStrongestPath(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	res, err := floorFixture(t).Traverse(context.Background(), Query{Roots: []int64{1}, MaxNodes: 100, MaxDepth: 5})
	if err != nil {
		t.Fatal(err)
	}
	n := nodeByID(t, res, 4)
	if n.Confidence != model.ConfidenceExact || n.Depth != 3 {
		t.Fatalf("node 4: %s at depth %d, want exact at depth 3 (the all-exact path)", n.Confidence, n.Depth)
	}
	if len(res.Nodes) != 4 {
		t.Fatalf("%d nodes, want 4: the passes change confidence, not membership", len(res.Nodes))
	}
}

func TestFloorPassesRespectTheCallersFloorAndDepth(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	res, err := floorFixture(t).Traverse(context.Background(), Query{Roots: []int64{1}, MaxNodes: 100, MaxDepth: 2})
	if err != nil {
		t.Fatal(err)
	}
	if n := nodeByID(t, res, 4); n.Confidence != model.ConfidenceLow || n.Depth != 1 {
		t.Fatalf("node 4 within depth 2: %s at %d, want low at 1 (the exact path is 3 hops)", n.Confidence, n.Depth)
	}
}

func TestSinglePassWithTheSwitchOff(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	res, err := floorFixture(t).Traverse(context.Background(), Query{Roots: []int64{1}, MaxNodes: 100, MaxDepth: 5})
	if err != nil {
		t.Fatal(err)
	}
	// The 3-hop exact route (cost 3) is cheaper than 1 -low-> 4 (cost 13), so
	// one pass already reports exact; it keeps the fewest hops, the floors would not.
	if n := nodeByID(t, res, 4); n.Confidence != model.ConfidenceExact || n.Depth != 1 {
		t.Fatalf("node 4: %s at depth %d, want exact at depth 1: the switch is off", n.Confidence, n.Depth)
	}
}

// Node 4 of floorFixture made a hub. The weakest pass prunes it at depth 1
// (the low edge); the exact pass reports it at depth 3. The floors move
// Node.Depth to 3, and the pruned hub's record must move with it.
func TestFloorPassesKeepPrunedHubDepthWithTheNode(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	edges := []tedge{
		e(1, 4).withConf(model.ConfidenceLow),
		e(1, 2).withConf(model.ConfidenceExact),
		e(2, 3).withConf(model.ConfidenceExact),
		e(3, 4).withConf(model.ConfidenceExact),
	}
	for id := int64(100); id < 110; id++ {
		edges = append(edges, e(4, id))
	}
	res, err := build(t, edges).Traverse(context.Background(), Query{
		Roots: []int64{1}, MaxNodes: 100, MaxDepth: 5, HubDegreeLimit: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	n := nodeByID(t, res, 4)
	if n.Confidence != model.ConfidenceExact || n.Depth != 3 {
		t.Fatalf("node 4: %s at depth %d, want exact at depth 3 (the all-exact path)", n.Confidence, n.Depth)
	}
	if len(res.PrunedHubs) != 1 || res.PrunedHubs[0].SymbolID != 4 {
		t.Fatalf("PrunedHubs = %+v, want node 4", res.PrunedHubs)
	}
	if got := res.PrunedHubs[0].Depth; got != n.Depth {
		t.Fatalf("PrunedHub{4}.Depth = %d, Node{4}.Depth = %d: the two records of one node disagree", got, n.Depth)
	}
}
