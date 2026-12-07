package graph

import (
	"context"
	"fmt"
	"reflect"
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
// and hub for hub in every direction, under every cap, with and without hub
// pruning and a kind filter.
func TestTraverseSQLAndCSRAgree(t *testing.T) {
	ctx := context.Background()
	confs := []model.Confidence{model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow}
	kinds := []model.EdgeKind{model.EdgeCalls, model.EdgeReferences}
	seen := map[[2]int64]bool{}
	var edges []tedge
	for i := int64(1); i <= 60; i++ {
		for k := int64(1); k <= 3; k++ {
			dst := (i*7+k*11)%60 + 1
			if dst == i || seen[[2]int64{i, dst}] {
				continue
			}
			seen[[2]int64{i, dst}] = true
			edges = append(edges, e(i, dst).withConf(confs[(i+k)%4]).withKind(kinds[(i*k)%2]))
		}
	}
	// Node 61 is a hub: every tenth node calls it and it fans out to sixty, past
	// the floor a percentile-derived limit never goes below (minHubDegree).
	for i := int64(10); i <= 60; i += 10 {
		edges = append(edges, e(i, 61).withConf(confs[i%4]))
	}
	for dst := int64(70); dst < 130; dst++ {
		edges = append(edges, e(61, dst).withConf(confs[dst%4]).withKind(kinds[dst%2]))
	}
	g := build(t, edges)
	c, err := NewCSRGraph(1, toRecords(edges))
	if err != nil {
		t.Fatal(err)
	}
	variants := []struct {
		name string
		q    Query
	}{
		{"plain", Query{}},
		{"hub limit", Query{HubDegreeLimit: 6}},
		{"hub percentile", Query{HubPercentile: 0.95}},
		{"kinds", Query{Kinds: []model.EdgeKind{model.EdgeCalls}}},
		{"kinds and hub limit", Query{Kinds: []model.EdgeKind{model.EdgeCalls}, HubDegreeLimit: 4}},
	}
	for _, v := range variants {
		pruned := 0
		for _, dir := range []Direction{Outgoing, Incoming, Both} {
			for _, maxNodes := range []int{5, 17, 1000} {
				pruned += agree(ctx, t, g, c, v.q, fmt.Sprintf("%s dir %v cap %d", v.name, dir, maxNodes), dir, maxNodes)
			}
		}
		if hubs := v.q.HubDegreeLimit > 0 || v.q.HubPercentile > 0; hubs != (pruned > 0) {
			t.Errorf("%s: %d hub(s) pruned across all walks; the fixture does not exercise this variant", v.name, pruned)
		}
	}
}

// agree runs q on both stores, reports any difference, and returns how many
// hubs the walk pruned.
func agree(ctx context.Context, t *testing.T, g *Graph, c *CSRGraph, q Query, at string, dir Direction, maxNodes int) int {
	t.Helper()
	q.Roots, q.Direction, q.MaxDepth, q.MaxNodes, q.singleFloor = []int64{1, 30}, dir, 4, maxNodes, true
	a, err := g.Traverse(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Traverse(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if a.Truncated != b.Truncated || a.TruncatedReason != b.TruncatedReason {
		t.Errorf("%s: sql truncated %v %q, csr %v %q", at, a.Truncated, a.TruncatedReason, b.Truncated, b.TruncatedReason)
	}
	if !reflect.DeepEqual(a.PrunedHubs, b.PrunedHubs) {
		t.Errorf("%s: sql pruned %+v, csr %+v", at, a.PrunedHubs, b.PrunedHubs)
	}
	if len(a.Nodes) != len(b.Nodes) {
		t.Fatalf("%s: sql %d nodes, csr %d", at, len(a.Nodes), len(b.Nodes))
	}
	for i := range a.Nodes {
		x, y := a.Nodes[i], b.Nodes[i]
		if x.SymbolID != y.SymbolID || x.Depth != y.Depth || x.Via != y.Via || x.Confidence != y.Confidence || x.cost != y.cost {
			t.Errorf("%s node %d: sql %+v (cost %d), csr %+v (cost %d)", at, i, x, x.cost, y, y.cost)
		}
	}
	return len(a.PrunedHubs)
}

// bothStores runs q on the SQL graph and on a CSR graph over the same edges.
func bothStores(t *testing.T, edges []tedge, q Query, check func(t *testing.T, res Result)) {
	t.Helper()
	t.Run("sql", func(t *testing.T) {
		res, err := build(t, edges).Traverse(context.Background(), q)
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
		res, err := c.Traverse(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		check(t, res)
	})
}

// Hub 4 is reached first by the cheap, deep route 1 -exact-> 2 -exact-> 3
// -exact-> 4 (cost 3, depth 3) and pruned there; the dearer, shallow route
// 1 -low-> 4 (cost 13, depth 1) then lowers its depth. The pruned hub's
// record must report the lowered depth, and nothing behind the hub is read.
func TestHubPruningDepthDropsAfterThePrune(t *testing.T) {
	edges := []tedge{
		e(1, 2).withConf(model.ConfidenceExact),
		e(2, 3).withConf(model.ConfidenceExact),
		e(3, 4).withConf(model.ConfidenceExact),
		e(1, 4).withConf(model.ConfidenceLow),
	}
	for id := int64(100); id < 110; id++ {
		edges = append(edges, e(4, id))
	}
	q := Query{Roots: []int64{1}, Direction: Outgoing, MaxDepth: 5, MaxNodes: 100, HubDegreeLimit: 5, singleFloor: true}
	bothStores(t, edges, q, func(t *testing.T, res Result) {
		n := nodeByID(t, res, 4)
		if n.Depth != 1 || n.Confidence != model.ConfidenceExact || n.cost != 3 {
			t.Fatalf("node 4 = depth %d, %s, cost %d; want depth 1, exact, cost 3", n.Depth, n.Confidence, n.cost)
		}
		if len(res.PrunedHubs) != 1 || res.PrunedHubs[0] != (PrunedHub{SymbolID: 4, Degree: 10, Depth: 1}) {
			t.Fatalf("PrunedHubs = %+v, want [{4 10 1}]: the record must follow the node's lowered depth", res.PrunedHubs)
		}
		if got, want := ids(res.Nodes), []int64{1, 2, 3, 4}; !equalIDs(got, want) {
			t.Fatalf("nodes = %v, want %v: nothing behind the hub", got, want)
		}
	})
}

// Roots 1 and 5 are both hubs, each reachable from the other, and 1 sits on
// a cycle through 2. A root is never pruned, however it is rediscovered, and
// keeps depth 0; hub 3, which is no root, is pruned.
func TestHubPruningNeverPrunesARootRediscoveredThroughACycle(t *testing.T) {
	edges := []tedge{e(1, 2), e(2, 1), e(1, 5), e(5, 1), e(2, 3)}
	for id := int64(100); id < 110; id++ {
		edges = append(edges, e(1, id), e(5, id+100), e(3, id+200))
	}
	q := Query{Roots: []int64{1, 5}, Direction: Outgoing, MaxDepth: 4, MaxNodes: 1000, HubDegreeLimit: 5, singleFloor: true}
	bothStores(t, edges, q, func(t *testing.T, res Result) {
		for _, root := range []int64{1, 5} {
			if n := nodeByID(t, res, root); n.Depth != 0 || n.Via != "" {
				t.Fatalf("root %d = depth %d via %q, want depth 0 via nothing", root, n.Depth, n.Via)
			}
		}
		nodeByID(t, res, 100) // behind root 1
		nodeByID(t, res, 200) // behind root 5
		if len(res.PrunedHubs) != 1 || res.PrunedHubs[0].SymbolID != 3 || res.PrunedHubs[0].Depth != 2 {
			t.Fatalf("PrunedHubs = %+v, want only hub 3, at depth 2", res.PrunedHubs)
		}
		if _, ok := findNode(res, 300); ok {
			t.Fatal("node 300 found: hub 3 was expanded")
		}
	})
}

// fakeHooks serves costSearch from an in-memory edge list and records every
// expand call's ids, so a test can count round trips and see what each read.
type fakeHooks struct {
	out     map[int64][]hop
	expands [][]int64
	degrees [][]int64
}

func newFakeHooks(edges []tedge) *fakeHooks {
	f := &fakeHooks{out: map[int64][]hop{}}
	for _, ed := range edges {
		f.out[ed.src] = append(f.out[ed.src], hop{from: ed.src, to: ed.dst, kind: ed.kind, conf: ed.conf})
	}
	return f
}

func (f *fakeHooks) hooks(withDegrees bool) searchHooks {
	hk := searchHooks{expand: func(_ context.Context, from []int64, visit func(hop) error) error {
		f.expands = append(f.expands, append([]int64(nil), from...))
		for _, id := range from {
			for _, hp := range f.out[id] {
				if err := visit(hp); err != nil {
					return err
				}
			}
		}
		return nil
	}}
	if withDegrees {
		hk.degrees = func(_ context.Context, ids []int64) (map[int64]int, error) {
			f.degrees = append(f.degrees, append([]int64(nil), ids...))
			deg := make(map[int64]int, len(ids))
			for _, id := range ids {
				deg[id] = len(f.out[id])
			}
			return deg, nil
		}
	}
	return hk
}

// Node 3 has two routes of cost 2: 1 -high-> 3 (one hop) and
// 1 -exact-> 2 -exact-> 3 (two hops, stronger). The deeper label pops first,
// the shallower one still passes, and node 3 must still be read once.
func TestCostSearchExpandsANodeOncePerBatch(t *testing.T) {
	f := newFakeHooks([]tedge{
		e(1, 3).withConf(model.ConfidenceHigh),
		e(1, 2).withConf(model.ConfidenceExact),
		e(2, 3).withConf(model.ConfidenceExact),
		e(3, 4).withConf(model.ConfidenceExact),
	})
	res, err := costSearch(context.Background(), Query{MaxDepth: 5, MaxNodes: 100}, []int64{1}, 0, f.hooks(false))
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range f.expands {
		seen := map[int64]bool{}
		for _, id := range call {
			if seen[id] {
				t.Fatalf("expand call %v reads node %d twice", call, id)
			}
			seen[id] = true
		}
	}
	if n := nodeByID(t, res, 3); n.Depth != 1 {
		t.Fatalf("node 3 at depth %d, want 1", n.Depth)
	}
	if n := nodeByID(t, res, 4); n.Depth != 2 || n.cost != 3 {
		t.Fatalf("node 4 = depth %d cost %d, want depth 2 cost 3", n.Depth, n.cost)
	}
}

// The same two equal-cost routes into node 3, with node 3 a hub: it is
// degree-checked once and pruned once.
func TestCostSearchPrunesADuplicatedHubOnce(t *testing.T) {
	edges := []tedge{
		e(1, 3).withConf(model.ConfidenceHigh),
		e(1, 2).withConf(model.ConfidenceExact),
		e(2, 3).withConf(model.ConfidenceExact),
	}
	for id := int64(100); id < 110; id++ {
		edges = append(edges, e(3, id))
	}
	f := newFakeHooks(edges)
	res, err := costSearch(context.Background(), Query{MaxDepth: 5, MaxNodes: 100}, []int64{1}, 5, f.hooks(true))
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range f.degrees {
		seen := map[int64]bool{}
		for _, id := range call {
			if seen[id] {
				t.Fatalf("degrees call %v reads node %d twice", call, id)
			}
			seen[id] = true
		}
	}
	if len(res.PrunedHubs) != 1 || res.PrunedHubs[0].SymbolID != 3 || res.PrunedHubs[0].Depth != 1 {
		t.Fatalf("PrunedHubs = %+v, want node 3 once, at depth 1", res.PrunedHubs)
	}
}

// Mixed confidences give a walk of depth D up to about 13*D distinct route
// costs. The reads must still be one round per hop level, not one per cost:
// at most MaxDepth expand calls and MaxDepth degree calls, each node read at
// most once.
func TestCostSearchReadsOncePerLevelNotPerCost(t *testing.T) {
	confs := []model.Confidence{model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow}
	const layers, width, maxDepth = 6, 8, 5
	node := func(layer, i int) int64 { return int64(layer*100 + i) }
	var edges []tedge
	edges = append(edges, e(1, node(1, 0)).withConf(model.ConfidenceLow))
	for i := 0; i < width; i++ {
		edges = append(edges, e(1, node(1, i)).withConf(confs[i%4]))
	}
	for layer := 1; layer < layers; layer++ {
		for i := 0; i < width; i++ {
			for k := 0; k < 3; k++ {
				edges = append(edges, e(node(layer, i), node(layer+1, (i+k*3)%width)).withConf(confs[(i+k+layer)%4]))
			}
		}
	}
	// A hub on layer 2, so the degree reads are exercised too.
	for k := 0; k < 20; k++ {
		edges = append(edges, e(node(2, 0), int64(9000+k)))
	}
	for _, hubLimit := range []int{0, 10} {
		f := newFakeHooks(edges)
		res, err := costSearch(context.Background(), Query{MaxDepth: maxDepth, MaxNodes: 10_000}, []int64{1}, hubLimit, f.hooks(hubLimit > 0))
		if err != nil {
			t.Fatal(err)
		}
		costs := map[int]bool{}
		for _, n := range res.Nodes {
			costs[n.cost] = true
		}
		if len(costs) <= maxDepth+1 {
			t.Fatalf("hub limit %d: only %d distinct costs; the fixture must have more than levels", hubLimit, len(costs))
		}
		if len(f.expands) > maxDepth {
			t.Errorf("hub limit %d: %d expand calls for %d distinct costs, want at most %d (one per level)",
				hubLimit, len(f.expands), len(costs), maxDepth)
		}
		if len(f.degrees) > maxDepth {
			t.Errorf("hub limit %d: %d degree calls, want at most %d (one per level)", hubLimit, len(f.degrees), maxDepth)
		}
		for what, calls := range map[string][][]int64{"expand": f.expands, "degrees": f.degrees} {
			seen := map[int64]bool{}
			for _, call := range calls {
				for _, id := range call {
					if seen[id] {
						t.Errorf("hub limit %d: %s read node %d twice", hubLimit, what, id)
					}
					seen[id] = true
				}
			}
		}
	}
}

// Reading a level ahead must not cost a capped walk rows it never uses. The
// root's level holds a cheap node, 2, whose forty exact children fill the cap
// of 20, and five low nodes the walk never reaches. Read-ahead of that level
// would read the five; the cap is in sight, so only 1 and 2 are read.
func TestCostSearchReadsNothingTheCapCutsOff(t *testing.T) {
	edges := []tedge{e(1, 2).withConf(model.ConfidenceExact)}
	for id := int64(10); id < 15; id++ {
		edges = append(edges, e(1, id).withConf(model.ConfidenceLow), e(id, id+100))
	}
	for id := int64(200); id < 240; id++ {
		edges = append(edges, e(2, id).withConf(model.ConfidenceExact), e(id, id+100))
	}
	for _, hubLimit := range []int{0, 100} {
		f := newFakeHooks(edges)
		res, err := costSearch(context.Background(), Query{MaxDepth: 3, MaxNodes: 20}, []int64{1}, hubLimit, f.hooks(hubLimit > 0))
		if err != nil {
			t.Fatal(err)
		}
		if !res.Truncated {
			t.Fatalf("hub limit %d: not truncated; the fixture must hit the cap", hubLimit)
		}
		for what, calls := range map[string][][]int64{"expand": f.expands, "degrees": f.degrees} {
			for _, call := range calls {
				for _, id := range call {
					if _, ok := findNode(res, id); !ok {
						t.Errorf("hub limit %d: %s read node %d, which the cap kept out of the result", hubLimit, what, id)
					}
				}
			}
		}
	}
}
