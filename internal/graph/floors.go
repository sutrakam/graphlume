package graph

import (
	"context"
	"sort"

	"github.com/sutrakam/graphlume/pkg/model"
)

// floorOrder is strongest first.
var floorOrder = []model.Confidence{
	model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow,
}

// floorPasses walks once per confidence floor, from exact down to the
// caller's own floor, and reports each node at the strongest floor that
// reaches it, with that pass's depth and final hop. The weakest pass is the
// walk the caller asked for: it decides which nodes are in the answer and
// whether the answer is truncated. A node a stronger pass reaches is
// therefore reported no weaker than its best path, and never stronger.
//
// It costs up to four walks. Each is bounded by the caller's MaxDepth and
// MaxNodes, and the stronger passes cross fewer edges.
func (g *Graph) floorPasses(ctx context.Context, q Query) (Result, error) {
	floors := make([]model.Confidence, 0, len(floorOrder))
	for _, f := range floorOrder {
		if q.MinConfidence == "" || f.Rank() >= q.MinConfidence.Rank() {
			floors = append(floors, f)
		}
	}
	base := q
	base.singleFloor = true
	weakest, err := g.Traverse(ctx, base)
	if err != nil || len(floors) <= 1 {
		return weakest, err
	}

	at := make(map[int64]int, len(weakest.Nodes))
	for i, n := range weakest.Nodes {
		at[n.SymbolID] = i
	}
	settled := make(map[int64]bool, len(weakest.Nodes))
	// Strongest first: the first pass to reach a node gives its confidence.
	for _, f := range floors[:len(floors)-1] {
		pass := base
		pass.MinConfidence = f
		r, err := g.Traverse(ctx, pass)
		if err != nil {
			return Result{}, err
		}
		if r.Truncated && !weakest.Truncated {
			weakest.Truncated = true
			weakest.TruncatedReason = r.TruncatedReason
		}
		for _, n := range r.Nodes {
			i, ok := at[n.SymbolID]
			if !ok || settled[n.SymbolID] {
				continue
			}
			settled[n.SymbolID] = true
			// >=, not >: the weakest pass already reports a node's cheapest
			// route's confidence (search.go), possibly at fewer hops than
			// that route has; the floor's pass supplies the route's depth.
			if n.Confidence.Rank() >= weakest.Nodes[i].Confidence.Rank() {
				kept := weakest.Nodes[i]
				kept.Confidence, kept.Depth, kept.Via, kept.cost = n.Confidence, n.Depth, n.Via, n.cost
				weakest.Nodes[i] = kept
			}
		}
	}
	// A pruned hub is still a node, and its record must carry the depth the
	// floors just gave that node.
	for i, ph := range weakest.PrunedHubs {
		weakest.PrunedHubs[i].Depth = weakest.Nodes[at[ph.SymbolID]].Depth
	}
	weakest.sortPrunedHubs()
	sort.Slice(weakest.Nodes, func(i, j int) bool {
		a, b := weakest.Nodes[i], weakest.Nodes[j]
		if a.cost != b.cost {
			return a.cost < b.cost
		}
		if a.Depth != b.Depth {
			return a.Depth < b.Depth
		}
		return a.SymbolID < b.SymbolID
	})
	return weakest, nil
}
