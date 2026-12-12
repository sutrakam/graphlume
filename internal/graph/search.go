package graph

import (
	"container/heap"
	"context"
	"fmt"
	"time"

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
// equal cost are expanded together, and their edges come from a reader that
// reads a hop level per round trip, not a cost (see reader).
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
	// hubSeen marks nodes whose hub check has been reported on.
	hubSeen := make(map[int64]bool)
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
	rd := newReader(hk, hubLimit, q.MaxDepth, isRoot, res.Nodes)

	for h.Len() > 0 {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		if !q.Deadline.IsZero() && !time.Now().Before(q.Deadline) {
			res.truncate(deadlineReason)
			return res.done(hubLimit, index), nil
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

		if len(batch) == 0 {
			continue
		}
		ids := make([]int64, len(batch))
		for i, l := range batch {
			ids[i] = l.node
		}
		if err := rd.ensure(ctx, ids, q.MaxNodes-len(res.Nodes), index); err != nil {
			return Result{}, err
		}

		deepest, kept := 0, 0
		for _, l := range batch {
			if hubLimit > 0 && !isRoot[l.node] && !hubSeen[l.node] {
				// Checked once, when the node is first due for expansion: a hub
				// read ahead but never due is not reported.
				hubSeen[l.node] = true
				if rd.isHub(l.node) {
					res.PrunedHubs = append(res.PrunedHubs, PrunedHub{SymbolID: l.node, Degree: rd.deg[l.node]})
				}
			}
			if rd.isHub(l.node) {
				continue
			}
			kept++
			deepest = max(deepest, l.depth)
			d := l.depth + 1
			for _, hp := range rd.adj[l.node] {
				if e, ok := expanded[hp.to]; ok && e <= d {
					continue
				}
				heap.Push(&h, label{
					node: hp.to, cost: l.cost + EdgeCost(hp.conf), depth: d,
					conf: weaker(l.conf, hp.conf), via: hp.kind,
				})
			}
		}
		if kept > 0 && hk.afterLevel != nil {
			hk.afterLevel(deepest + 1)
		}
		if kept > 0 && q.OnLevel != nil {
			q.OnLevel(deepest+1, len(res.Nodes))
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

// reader reads nodes' degrees and edges for costSearch, one hop level per
// round trip.
//
// The search wants nodes in cost order, and with mixed confidences a walk of
// depth D has up to about 13*D distinct costs. Reading only the nodes each
// cost batch needs would be one round trip per cost (two with hub pruning).
// So each read also reads ahead the next level of a breadth-first walk over
// the edges already read: every node one hop past the last level, through
// nodes that are not hubs. A walk the node cap does not cut short expands
// every one of those nodes anyway, each at its fewest hops, which is below
// MaxDepth; so it reads at most MaxDepth times, and reads exactly the rows a
// per-batch reader would. Either way no node is read twice.
//
// A walk the cap cuts short is different: the cheapest nodes fill the cap
// first, and a level read ahead can hold dear nodes the search never reaches.
// Reading them would spend rows to save round trips, and rows are what cost
// (MaxNodes is the knob that keeps a walk fast). So a level is read ahead
// only while its new nodes, and the next level's as the branching so far
// predicts them, fit in the room the cap leaves. Once they do not, read-ahead
// stops for good and each batch reads only what it needs.
//
// Reading changes no result: the search pushes the same labels whether a
// node's edges were read for its own batch or ahead of it.
type reader struct {
	hk       searchHooks
	hubLimit int
	maxDepth int
	isRoot   map[int64]bool
	// deg is each degree-checked node's degree; adj each read node's edges.
	// A node in deg but not adj is a hub.
	deg map[int64]int
	adj map[int64][]hop
	// level is the next read-ahead level, at hop depth levelDepth, and
	// reached every node ever placed in a level. ahead is false once
	// read-ahead has stopped.
	level      []int64
	levelDepth int
	prevLevel  int // size of the level read before this one
	reached    map[int64]bool
	ahead      bool
}

func newReader(hk searchHooks, hubLimit, maxDepth int, isRoot map[int64]bool, roots []Node) *reader {
	rd := &reader{
		hk: hk, hubLimit: hubLimit, maxDepth: maxDepth, isRoot: isRoot,
		deg: map[int64]int{}, adj: map[int64][]hop{}, reached: map[int64]bool{}, ahead: true,
	}
	for _, n := range roots {
		rd.level = append(rd.level, n.SymbolID)
		rd.reached[n.SymbolID] = true
	}
	return rd
}

func (rd *reader) isHub(id int64) bool {
	if rd.hubLimit <= 0 || rd.isRoot[id] {
		return false
	}
	d, ok := rd.deg[id]
	return ok && d > rd.hubLimit
}

// unread reports whether id still needs a degree check or its edges.
func (rd *reader) unread(id int64) bool {
	if rd.hubLimit > 0 && !rd.isRoot[id] {
		if _, ok := rd.deg[id]; !ok {
			return true
		}
	}
	if rd.isHub(id) {
		return false
	}
	_, ok := rd.adj[id]
	return !ok
}

// ensure makes every node in need degree-checked and, unless a hub, read. room
// is how many more nodes the result can take; index is the result so far.
func (rd *reader) ensure(ctx context.Context, need []int64, room int, index map[int64]int) error {
	var ids []int64
	for _, id := range need {
		if rd.unread(id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	readLevel := false
	if rd.ahead && len(rd.level) > 0 {
		fresh := 0
		for _, id := range rd.level {
			if _, ok := index[id]; !ok {
				fresh++
			}
		}
		// The level's own new nodes, and the next level's as the branching so
		// far predicts them, must fit in the room left.
		predicted := fresh * len(rd.level) / max(1, rd.prevLevel)
		if fresh+predicted > room {
			rd.ahead = false
		} else {
			readLevel = true
			inIDs := make(map[int64]bool, len(ids))
			for _, id := range ids {
				inIDs[id] = true
			}
			for _, id := range rd.level {
				if !inIDs[id] && rd.unread(id) {
					inIDs[id] = true
					ids = append(ids, id)
				}
			}
		}
	}

	if rd.hubLimit > 0 {
		var unknown []int64
		for _, id := range ids {
			if _, ok := rd.deg[id]; !ok && !rd.isRoot[id] {
				unknown = append(unknown, id)
			}
		}
		if len(unknown) > 0 {
			deg, err := rd.hk.degrees(ctx, unknown)
			if err != nil {
				return err
			}
			for _, id := range unknown {
				rd.deg[id] = deg[id]
			}
		}
	}
	var toRead []int64
	for _, id := range ids {
		if !rd.isHub(id) {
			if _, ok := rd.adj[id]; !ok {
				rd.adj[id] = nil
				toRead = append(toRead, id)
			}
		}
	}
	if len(toRead) > 0 {
		if err := rd.hk.expand(ctx, toRead, func(hp hop) error {
			rd.adj[hp.from] = append(rd.adj[hp.from], hp)
			return nil
		}); err != nil {
			return err
		}
	}

	if readLevel {
		var next []int64
		if rd.levelDepth+1 < rd.maxDepth {
			for _, id := range rd.level {
				for _, hp := range rd.adj[id] {
					if !rd.reached[hp.to] {
						rd.reached[hp.to] = true
						next = append(next, hp.to)
					}
				}
			}
		}
		rd.prevLevel = len(rd.level)
		rd.level, rd.levelDepth = next, rd.levelDepth+1
	}
	return nil
}
