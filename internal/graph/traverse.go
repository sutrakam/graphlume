package graph

import (
	"context"
	"sort"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Default bounds applied when a Query leaves them unset.
//
// The defaults are deliberately small. An unbounded traversal over a real
// repository's edge table is not a slow query, it is an out-of-memory
// condition, and a caller that forgot to set a limit should get a usable answer
// with Truncated set rather than take the process down.
const (
	DefaultMaxDepth = 3
	DefaultMaxNodes = 1000
)

// Query describes one bounded traversal.
type Query struct {
	// Roots are the symbols to start from. They are returned as depth-0 nodes.
	// Duplicates and unknown ids are harmless.
	Roots []int64

	// Kinds restricts which edge kinds may be traversed. Empty means all.
	Kinds []model.EdgeKind

	// MinConfidence excludes weaker edges from expansion entirely, so they
	// neither appear in the result nor contribute paths through themselves.
	// Zero value means no threshold.
	MinConfidence model.Confidence

	// MaxDepth bounds hops from the nearest root. <= 0 uses DefaultMaxDepth.
	MaxDepth int

	// MaxNodes is a hard cap on returned nodes, roots included. <= 0 uses
	// DefaultMaxNodes. Hitting it sets Truncated.
	MaxNodes int

	// Direction selects which way edges are followed.
	Direction Direction

	// HubDegreeLimit stops the walk from expanding THROUGH a node whose degree
	// exceeds it. The node is still reported — it is reachable and the caller
	// should see it — but its neighbours are not explored.
	//
	// This is the cheapest accuracy win available here. A depth-3 walk that
	// crosses a logging helper reaches most of the repository and returns an
	// answer that is technically correct and practically useless. Cutting the
	// traversal beats cutting the response, because by the time the response is
	// cut the walk has already been paid for.
	//
	// Zero disables pruning, and disabling it is the default: an existing
	// caller's results must not change under it. Roots are never pruned — a
	// caller asking about a hub must still get its neighbours.
	HubDegreeLimit int

	// HubPercentile derives HubDegreeLimit from the run's own degree
	// distribution when HubDegreeLimit is zero — 0.99 means "wider than 99% of
	// nodes in this index". A fixed limit does not transfer between a
	// 5k-symbol service and a 500k-symbol monolith; a percentile does.
	//
	// The derived value is floored at minHubDegree, because the widest node in
	// a narrow graph is not a hub. Values outside (0,1] are an error rather
	// than a silent clamp: a caller who wrote 99 meaning 99% has a bug, and
	// quietly pruning at the maximum degree would hide it.
	HubPercentile float64

	// Deadline, when set, stops the walk once the time passes: the nodes
	// reached so far are returned, with Truncated set and TruncatedReason
	// starting "deadline". Zero means no soft deadline. See SoftDeadline.
	Deadline time.Time

	// OnLevel, when set, runs after each expanded level with the depth just
	// reached and the nodes found so far. It lets a caller report progress; it
	// must not block, and the walk's result does not depend on it.
	OnLevel func(depth, nodes int)

	// singleFloor is set on the passes floorPasses makes, so they run the
	// plain walk.
	singleFloor bool
}

// Node is one reachable symbol.
//
// It deliberately carries no evidence. A node is usually reachable by many
// edges, so there is no single location that justifies it; use Neighbours or
// Paths when the caller needs to show its work.
type Node struct {
	SymbolID int64 `json:"symbol_id"`

	// Depth is hops from the nearest root. Roots are 0.
	Depth int `json:"depth"`

	// Via is the edge kind of the final hop that reached this node. Empty for
	// roots.
	Via model.EdgeKind `json:"via,omitempty"`

	// Confidence is the MINIMUM confidence along this node's cheapest route
	// within MaxDepth hops — how strongly the reachability itself is believed,
	// not how strongly any one edge is. Roots are exact because a root is an
	// input, not an inference.
	Confidence model.Confidence `json:"confidence"`

	// cost is the accumulated EdgeCost of this node's cheapest route — the
	// same route that determined Via and Confidence above. It is not exported:
	// it exists only to order Result.Nodes so that a chain of proofs outranks a
	// shorter chain of guesses, not to be presented to callers as a score.
	// Traverse searches in this order (search.go), so under a MaxNodes cap the
	// nodes kept are the cheapest ones.
	cost int
}

// Cost is the accumulated EdgeCost of the path recorded for this node.
//
// It is exposed as a read-only accessor, not a field, because it is not a
// score to present to a reader: the units are arbitrary and deliberately
// uncalibrated (see cost.go). It exists so a caller that re-groups or merges
// Nodes — impact's diff path merges one traversal per changed symbol — can
// reproduce Result.finish's ranking instead of inventing a second one. A
// caller that only consumes Nodes in the order given never needs it.
func (n Node) Cost() int { return n.cost }

// Result is a traversal's answer plus an honest account of its completeness.
type Result struct {
	// Nodes is ordered by (Depth, SymbolID) so output is stable across runs.
	Nodes []Node `json:"nodes"`

	// Truncated reports that the reachable set is larger than what Nodes
	// contains. It is set for the caller's own MaxDepth as well as for
	// MaxNodes: a bound the caller chose still produces an incomplete answer,
	// and anything computing a risk score from this needs to know.
	//
	// TruncatedReason states every bound that fired, joined by "; ". That
	// separator is RESERVED: it separates independent reasons and appears
	// nowhere inside one. A caller that aggregates many walks — impact's diff
	// path merges one per changed symbol — splits on it to count each fact
	// once, and a "; " inside a single sentence would split that sentence in
	// half and report the two halves as separate facts with different counts.
	Truncated       bool   `json:"truncated"`
	TruncatedReason string `json:"truncated_reason,omitempty"`

	// PrunedHubs names every node whose expansion was refused by
	// Query.HubDegreeLimit, ordered by (Depth, SymbolID) so runs agree. A
	// traversal that quietly declined to explore somewhere is the same failure
	// as one that quietly hit a limit: the caller cannot tell a complete answer
	// from a bounded one. Empty unless hub pruning was asked for.
	PrunedHubs []PrunedHub `json:"pruned_hubs,omitempty"`
}

// Traverse walks the graph outward from q.Roots within the bounds in q.
//
// Semantics worth knowing before relying on the output:
//
//   - Routes are searched cheapest first (search.go), so when MaxNodes
//     truncates, the nodes kept are the MaxNodes cheapest: a chain of proofs
//     is never dropped behind a shorter chain of guesses.
//
//   - Node.Depth is the fewest hops from a root, except with
//     engine.edge_correctness on (below), where it is the hop count of the
//     strongest floor's route, and PrunedHub.Depth follows it. Cycles
//     terminate and diamonds are not double-counted.
//
//   - Node.Via, Node.Confidence and its cost come from the node's cheapest
//     route within MaxDepth hops (ties: stronger path confidence, fewer hops,
//     edge kind, symbol id), which may be longer than its shortest route.
//
//   - A walk that is not truncated returns the same node set as a plain BFS.
//     With engine.edge_correctness on, Traverse walks once per confidence floor
//     and reports each node's strongest path (floors.go).
func (g *Graph) Traverse(ctx context.Context, q Query) (Result, error) {
	if engine.EdgeCorrectness() && !q.singleFloor {
		return g.floorPasses(ctx, q)
	}
	scans, err := q.Direction.scans()
	if err != nil {
		return Result{}, err
	}
	if q.MaxDepth <= 0 {
		q.MaxDepth = DefaultMaxDepth
	}
	if q.MaxNodes <= 0 {
		q.MaxNodes = DefaultMaxNodes
	}
	if len(q.Roots) == 0 {
		return Result{}, nil
	}

	runID, err := g.run(ctx)
	if err != nil {
		return Result{}, err
	}

	if g.useCSR && g.runID == 0 && g.afterLevel == nil {
		c, err := g.csrFor(ctx, runID)
		if err != nil {
			return Result{}, err
		}
		if c != nil {
			return c.Traverse(ctx, q)
		}
	}

	// Resolved once per traversal, and only when asked for: hubLimit returns
	// immediately without touching the database unless HubDegreeLimit or
	// HubPercentile is set, so the default path issues exactly the queries it
	// always did and the published benchmark still describes it.
	hubLimit, err := g.hubLimit(ctx, runID, q, scans)
	if err != nil {
		return Result{}, err
	}

	hk := searchHooks{
		expand: func(ctx context.Context, from []int64, visit func(hop) error) error {
			for _, dir := range scans {
				if err := g.forEachHop(ctx, runID, from, q.Kinds, q.MinConfidence, dir, visit); err != nil {
					return err
				}
			}
			return nil
		},
		afterLevel: g.afterLevel,
	}
	if hubLimit > 0 {
		hk.degrees = func(ctx context.Context, ids []int64) (map[int64]int, error) {
			return g.degrees(ctx, runID, ids, q, scans)
		}
	}
	return costSearch(ctx, q, q.Roots, hubLimit, hk)
}

func (r *Result) truncate(reason string) {
	r.Truncated = true
	r.TruncatedReason = reason
}

// finish imposes a stable order. Discovery order is already grouped by depth,
// but within a level it follows whatever order SQLite returned rows in, which
// is an implementation detail callers must not depend on. Sorting costs
// O(result log result) — bounded by MaxNodes, never by graph size.
func (r Result) finish() Result {
	sort.Slice(r.Nodes, func(i, j int) bool {
		// Accumulated cost is the primary key: a node reached only through a
		// chain of guesses must rank behind one reached through proofs, even
		// when the guesses got there in fewer hops. An exact edge costs the
		// same as a plain hop (see EdgeCost), so for an all-exact walk cost
		// equals Depth and this comparison is a no-op — the tie-breakers below
		// decide exactly as they did before cost existed.
		if r.Nodes[i].cost != r.Nodes[j].cost {
			return r.Nodes[i].cost < r.Nodes[j].cost
		}
		// Existing deterministic tie-breakers stay exactly as they were.
		if r.Nodes[i].Depth != r.Nodes[j].Depth {
			return r.Nodes[i].Depth < r.Nodes[j].Depth
		}
		return r.Nodes[i].SymbolID < r.Nodes[j].SymbolID
	})
	r.sortPrunedHubs()
	return r
}

// sortPrunedHubs orders PrunedHubs by (Depth, SymbolID). They are discovered
// in whatever order SQLite returned frontier rows in, which is not an order
// callers may depend on. The order is total because a node is pruned at most
// once, at one depth.
func (r *Result) sortPrunedHubs() {
	sort.Slice(r.PrunedHubs, func(i, j int) bool {
		if r.PrunedHubs[i].Depth != r.PrunedHubs[j].Depth {
			return r.PrunedHubs[i].Depth < r.PrunedHubs[j].Depth
		}
		return r.PrunedHubs[i].SymbolID < r.PrunedHubs[j].SymbolID
	})
}
