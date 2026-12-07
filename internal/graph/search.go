package graph

import (
	"container/heap"
	"context"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// label is one route to a node: what the cost-ordered search queues.
type label struct {
	node  int64
	cost  int
	depth int
	conf  model.Confidence
	via   model.EdgeKind
}

// labelHeap orders routes cheapest first. Ties go to the stronger path
// confidence, then fewer hops, then edge kind, then symbol id, so the order
// never depends on the order rows were read in.
type labelHeap []label

func (h labelHeap) Len() int { return len(h) }
func (h labelHeap) Less(i, j int) bool {
	a, b := h[i], h[j]
	if a.cost != b.cost {
		return a.cost < b.cost
	}
	if a.conf.Rank() != b.conf.Rank() {
		return a.conf.Rank() > b.conf.Rank()
	}
	if a.depth != b.depth {
		return a.depth < b.depth
	}
	if a.via != b.via {
		return a.via < b.via
	}
	return a.node < b.node
}
func (h labelHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *labelHeap) Push(x any)   { *h = append(*h, x.(label)) }
func (h *labelHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

// searchHooks is what a graph store gives costSearch: how to read a set of
// nodes' edges, and their degrees when hub pruning is on.
type searchHooks struct {
	// expand calls visit once per edge leaving (or entering, by the query's
	// direction) each node in from, with hop.from set to that node.
	expand func(ctx context.Context, from []int64, visit func(hop) error) error
	// degrees is nil when hubLimit is 0.
	degrees func(ctx context.Context, ids []int64) (map[int64]int, error)
	// afterLevel, when set, runs after each expanded batch with the depth the
	// batch discovered into. A test seam.
	afterLevel func(depth int)
}

// costSearch walks outward from roots, cheapest route first.
//
// A node enters the result when its cheapest route is taken off the queue, so
// when MaxNodes fills, what was kept is the MaxNodes cheapest nodes: a chain
// of proofs is never dropped behind a shorter chain of guesses. Routes of
// equal cost are expanded together, one expand call per batch, which for an
// all-exact graph is exactly one call per BFS level.
//
// A node is expanded again only by a route with fewer hops than any before
// it. That route is dearer (the queue is cost-ordered) but reaches further
// before MaxDepth, so the walk finds every node BFS would, and Node.Depth
// ends as the fewest hops from a root.
func costSearch(ctx context.Context, q Query, roots []int64, hubLimit int, hk searchHooks) (Result, error) {
	var res Result
	index := make(map[int64]int, len(roots)*8)
	// expanded is the fewest hops at which each node was taken off the queue.
	expanded := make(map[int64]int, len(roots)*8)
	isRoot := make(map[int64]bool, len(roots))
	hub := make(map[int64]bool)
	var h labelHeap

	for _, r := range roots {
		if isRoot[r] {
			continue
		}
		if len(res.Nodes) >= q.MaxNodes {
			res.truncate(fmt.Sprintf(
				"node limit %d reached while seeding roots, and %d root(s) were dropped and nothing was expanded",
				q.MaxNodes, len(roots)-len(res.Nodes)))
			return res.done(hubLimit, index), nil
		}
		isRoot[r] = true
		index[r] = len(res.Nodes)
		// A root was named by the caller: exact, and reached through no edge.
		res.Nodes = append(res.Nodes, Node{SymbolID: r, Confidence: model.ConfidenceExact})
		heap.Push(&h, label{node: r, conf: model.ConfidenceExact})
	}

	for h.Len() > 0 {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		cost := h[0].cost
		var batch []label
		// One batch can reach a node twice: a deeper, stronger route pops
		// before a shallower one of the same cost, and the shallower one still
		// passes the expanded check below. Each later label for a node is
		// shallower than the one before it, so it replaces the earlier one in
		// place and the node is degree-checked and read once.
		inBatch := make(map[int64]int)
		for h.Len() > 0 && h[0].cost == cost {
			l := heap.Pop(&h).(label)
			if d, ok := expanded[l.node]; ok && d <= l.depth {
				continue
			}
			if at, ok := index[l.node]; !ok {
				if len(res.Nodes) >= q.MaxNodes {
					res.truncate(fmt.Sprintf(
						"node limit %d reached at depth %d, and the reachable set is larger than this result",
						q.MaxNodes, l.depth))
					return res.done(hubLimit, index), nil
				}
				index[l.node] = len(res.Nodes)
				res.Nodes = append(res.Nodes, Node{
					SymbolID: l.node, Depth: l.depth, Via: l.via, Confidence: l.conf, cost: l.cost,
				})
			} else if l.depth < res.Nodes[at].Depth {
				res.Nodes[at].Depth = l.depth
			}
			expanded[l.node] = l.depth
			if l.depth < q.MaxDepth {
				if i, dup := inBatch[l.node]; dup {
					batch[i] = l
				} else {
					inBatch[l.node] = len(batch)
					batch = append(batch, l)
				}
			}
		}

		if hubLimit > 0 && len(batch) > 0 {
			var unknown []int64
			for _, l := range batch {
				if _, checked := hub[l.node]; !checked && !isRoot[l.node] {
					unknown = append(unknown, l.node)
				}
			}
			if len(unknown) > 0 {
				deg, err := hk.degrees(ctx, unknown)
				if err != nil {
					return Result{}, err
				}
				for _, id := range unknown {
					hub[id] = deg[id] > hubLimit
					if hub[id] {
						res.PrunedHubs = append(res.PrunedHubs, PrunedHub{SymbolID: id, Degree: deg[id]})
					}
				}
			}
			kept := batch[:0]
			for _, l := range batch {
				if !hub[l.node] {
					kept = append(kept, l)
				}
			}
			batch = kept
		}
		if len(batch) == 0 {
			continue
		}

		from := make(map[int64]label, len(batch))
		ids := make([]int64, 0, len(batch))
		deepest := 0
		for _, l := range batch {
			from[l.node] = l
			ids = append(ids, l.node)
			deepest = max(deepest, l.depth)
		}
		err := hk.expand(ctx, ids, func(hp hop) error {
			p := from[hp.from]
			d := p.depth + 1
			if e, ok := expanded[hp.to]; ok && e <= d {
				return nil
			}
			heap.Push(&h, label{
				node: hp.to, cost: p.cost + EdgeCost(hp.conf), depth: d,
				conf: weaker(p.conf, hp.conf), via: hp.kind,
			})
			return nil
		})
		if err != nil {
			return Result{}, err
		}
		if hk.afterLevel != nil {
			hk.afterLevel(deepest + 1)
		}
	}

	// Nodes at the depth limit were never expanded, so whatever lies beyond
	// them is missing from this answer.
	atLimit := 0
	for _, n := range res.Nodes {
		if n.Depth == q.MaxDepth {
			atLimit++
		}
	}
	if atLimit > 0 {
		res.truncate(fmt.Sprintf(
			"depth limit %d reached, and %d node(s) at the limit were not expanded",
			q.MaxDepth, atLimit))
	}
	return res.done(hubLimit, index), nil
}

// done gives each pruned hub its node's final depth (a node's depth can drop
// after it was pruned), notes hub pruning, and imposes the stable order.
func (r Result) done(hubLimit int, index map[int64]int) Result {
	for i, ph := range r.PrunedHubs {
		r.PrunedHubs[i].Depth = r.Nodes[index[ph.SymbolID]].Depth
	}
	r.noteHubPruning(hubLimit)
	return r.finish()
}
