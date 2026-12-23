package graph

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/sutrakam/graphlume/pkg/model"
)

// DefaultMaxPaths bounds Paths when the caller passes no limit. An agent asking
// "how does A reach B" wants a handful of concrete routes, not an enumeration.
const DefaultMaxPaths = 10

// pathsNodeCap bounds how much of the graph the search may materialise.
//
// Paths keeps a predecessor list per discovered node, so unlike Traverse its
// memory is a function of the explored region rather than the returned paths.
// The cap is what stops "how does A reach B" from becoming a whole-graph load
// when B is unreachable and the frontier just keeps growing.
//
// It is not Traverse's budget and is not derived from it. Traverse bounds the
// nodes it RETURNS (Query.MaxNodes, DefaultMaxNodes = 1,000) because its
// result is the answer; Paths returns a handful of routes and has to explore
// far more than that to find them, so its bound is on memory: a depth entry
// and a predecessor list per node, a few tens of bytes each, which keeps the
// whole search to a few megabytes. It applies the same whichever way the
// edges are read (SQL, or the CSR snapshot), so the answer and the
// truncation error do not depend on which one is configured.
const pathsNodeCap = 100_000

// ErrPathsTruncated reports that a path search reached its node cap before
// it found the target. A route may still exist, so the search cannot answer
// "no route", and callers must not present it as one. It is returned wrapped,
// with the cap and the depth where the search stopped.
var ErrPathsTruncated = errors.New("graph: path search reached its node limit")

// Paths returns up to maxPaths shortest routes from `from` to `to`, each a
// slice of symbol ids beginning with from and ending with to.
//
// Only SHORTEST paths are returned. This is a bound, not an oversight: the
// number of distinct paths between two nodes in a dense code graph is
// exponential, so any complete answer is unusable, and the most direct routes
// are what actually explains a relationship. A longer, more circuitous route
// that happens to exist will not appear.
//
// An unreachable target is not an error; it returns no paths. A search that
// reaches its node cap before finding the target returns ErrPathsTruncated
// instead, because it cannot tell an unreachable target from a distant one.
// A search that finds the target on the level where the cap is reached
// returns every shortest route: past the cap it records no new symbol except
// the target, and reads that level to its end for the target's predecessors.
//
// The search is the same level-synchronous expansion Traverse uses — one query
// per depth, not one per node — with the predecessors of each newly discovered
// node recorded. Enumeration then walks that layered DAG backwards from `to`.
// Because every node in it was discovered by BFS, every backward step reaches a
// strictly shallower node and every walk terminates at `from`: the enumeration
// never backtracks out of a dead end, so producing maxPaths routes costs
// O(maxPaths x depth) rather than an exponential search.
func (g *Graph) Paths(ctx context.Context, from, to int64, maxPaths, maxDepth int) ([][]int64, error) {
	return g.PathsMatching(ctx, from, to, maxPaths, maxDepth, nil, "", nil)
}

// PathsMatching returns up to maxPaths shortest directed routes from `from` to `to`,
// filtered by edge kinds, minimum confidence, and excluded nodes.
func (g *Graph) PathsMatching(ctx context.Context, from, to int64, maxPaths, maxDepth int, kinds []model.EdgeKind, minConf model.Confidence, exclude func(id int64) bool) ([][]int64, error) {
	return g.PathsMatchingVia(ctx, from, 0, to, maxPaths, maxDepth, kinds, minConf, exclude)
}

// PathsMatchingVia returns up to maxPaths shortest directed routes from `from` to `to` optionally through `via`,
// filtered by edge kinds, minimum confidence, and excluded nodes.
func (g *Graph) PathsMatchingVia(
	ctx context.Context,
	from, via, to int64,
	maxPaths, maxDepth int,
	kinds []model.EdgeKind,
	minConf model.Confidence,
	exclude func(id int64) bool,
) ([][]int64, error) {
	if maxPaths <= 0 {
		maxPaths = DefaultMaxPaths
	}
	if maxDepth <= 0 {
		maxDepth = DefaultMaxDepth
	}

	if via != 0 && via != from && via != to {
		// 1. Search from -> via
		p1, err := g.PathsMatchingVia(ctx, from, 0, via, maxPaths, maxDepth, kinds, minConf, exclude)
		if err != nil || len(p1) == 0 {
			return nil, err
		}

		// 2. Search via -> to
		p2, err := g.PathsMatchingVia(ctx, via, 0, to, maxPaths, maxDepth, kinds, minConf, exclude)
		if err != nil || len(p2) == 0 {
			return nil, err
		}

		// Combine p1 and p2 into valid paths without cycles
		var combined [][]int64
		for _, path1 := range p1 {
			seen := make(map[int64]bool, len(path1))
			for _, id := range path1 {
				seen[id] = true
			}
			for _, path2 := range p2 {
				hasCycle := false
				for _, id := range path2[1:] {
					if seen[id] {
						hasCycle = true
						break
					}
				}
				if hasCycle {
					continue
				}
				totalLen := len(path1) + len(path2) - 1
				if totalLen-1 > maxDepth {
					continue
				}
				full := make([]int64, 0, totalLen)
				full = append(full, path1...)
				full = append(full, path2[1:]...)
				combined = append(combined, full)
				if len(combined) >= maxPaths {
					return combined, nil
				}
			}
		}
		return combined, nil
	}

	set, err := g.shortestRoutes(ctx, from, to, maxPaths, maxDepth, kinds, minConf, exclude)
	return set.Paths, err
}

// RouteSet is the shortest routes between two symbols with what the search
// knew beyond the routes it listed.
type RouteSet struct {
	// Paths are up to the requested number of routes, in id order.
	Paths [][]int64
	// Total is how many routes tie for shortest, counted up to MaxRouteCount.
	Total int
	// Capped says the search hit a limit: Total stopped at MaxRouteCount, or
	// the node cap was reached on the level the target was found on, so a tied
	// route may have gone unseen.
	Capped bool
	// Strongest is the weakest hop of the strongest route in the set: no
	// route this short holds a higher confidence on every hop. Empty when the
	// set has no route, or from and to are the same symbol.
	Strongest model.Confidence
	// Floor is set by PathsStrongest alone, and only when the listed routes
	// are longer than the shortest ones: every hop of every listed route is
	// at least this confidence, which no shorter route manages.
	Floor model.Confidence
	// Weaker is set with Floor: the shorter routes the search passed over,
	// each with a hop below Floor.
	Weaker *RouteSet
}

// MaxRouteCount is where counting tied routes stops.
const MaxRouteCount = 10_000

// PathsCounted is PathsMatching that also reports how many shortest routes
// tie and whether the search was capped. Unlike PathsMatching it is a plain
// from-to search: no waypoint, no via.
func (g *Graph) PathsCounted(ctx context.Context, from, to int64, maxPaths, maxDepth int, kinds []model.EdgeKind, minConf model.Confidence, exclude func(id int64) bool) (RouteSet, error) {
	if maxPaths <= 0 {
		maxPaths = DefaultMaxPaths
	}
	if maxDepth <= 0 {
		maxDepth = DefaultMaxDepth
	}
	return g.shortestRoutes(ctx, from, to, maxPaths, maxDepth, kinds, minConf, exclude)
}

// PathsStrongest is PathsCounted that prefers proof to brevity. The shortest
// routes are the answer when one of them is as strong as any route can be
// within maxDepth. When a longer route holds a higher confidence on every hop
// (a chain of compiler-proven calls behind a one-hop name match), the
// shortest of those stronger routes are returned instead, with Floor naming
// the confidence they hold and Weaker the shorter routes passed over, so a
// caller can say both exist.
//
// It costs one search when the shortest routes are already exact or nothing
// is reachable, and at most one more per confidence tier above the shortest
// routes' own. Each extra search crosses fewer edges than the first.
//
// A stronger search that reaches its node cap is skipped: the shortest routes
// are still a true answer. When the first search itself is truncated, a route
// a stronger search finds is returned without Weaker, since nothing is known
// about shorter ones.
func (g *Graph) PathsStrongest(ctx context.Context, from, to int64, maxPaths, maxDepth int, kinds []model.EdgeKind, minConf model.Confidence, exclude func(id int64) bool) (RouteSet, error) {
	if maxPaths <= 0 {
		maxPaths = DefaultMaxPaths
	}
	if maxDepth <= 0 {
		maxDepth = DefaultMaxDepth
	}
	return g.strongestRoutes(ctx, from, to, maxPaths, maxDepth, kinds, minConf, exclude)
}

func (g *Graph) strongestRoutes(ctx context.Context, from, to int64, maxPaths, maxDepth int, kinds []model.EdgeKind, minConf model.Confidence, exclude func(id int64) bool) (RouteSet, error) {
	base, baseErr := g.shortestRoutes(ctx, from, to, maxPaths, maxDepth, kinds, minConf, exclude)
	if baseErr != nil && !errors.Is(baseErr, ErrPathsTruncated) {
		return RouteSet{}, baseErr
	}
	if baseErr == nil && (len(base.Paths) == 0 || from == to) {
		// Unreachable at the weakest floor is unreachable at every floor.
		return base, nil
	}
	have := base.Strongest.Rank()
	if minConf.Rank() > have {
		have = minConf.Rank()
	}
	for _, f := range floorOrder {
		if f.Rank() <= have {
			break
		}
		strong, err := g.shortestRoutes(ctx, from, to, maxPaths, maxDepth, kinds, f, exclude)
		if errors.Is(err, ErrPathsTruncated) {
			continue
		}
		if err != nil {
			return RouteSet{}, err
		}
		if len(strong.Paths) == 0 {
			continue
		}
		strong.Floor = f
		if baseErr == nil {
			weaker := base
			strong.Weaker = &weaker
		}
		return strong, nil
	}
	return base, baseErr
}

func (g *Graph) shortestRoutes(ctx context.Context, from, to int64, maxPaths, maxDepth int, kinds []model.EdgeKind, minConf model.Confidence, exclude func(id int64) bool) (RouteSet, error) {
	if from == to {
		return RouteSet{Paths: [][]int64{{from}}, Total: 1}, nil
	}

	runID, err := g.run(ctx)
	if err != nil {
		return RouteSet{}, err
	}

	nodeCap := g.pathsCap
	if nodeCap <= 0 {
		nodeCap = pathsNodeCap
	}
	// The hops of one level come from the CSR snapshot when the Graph reads
	// one, under the condition Traverse uses it, else from SQL. The search is
	// level-synchronous and every level but the last is read in full before
	// the next, so the order hops arrive in within a level changes nothing:
	// the depths, the predecessor sets (sorted before enumeration) and the
	// point the cap is reached at are the same either way.
	hops := func(ctx context.Context, frontier []int64, kinds []model.EdgeKind, dir edgeDir, visit func(hop) error) error {
		return g.forEachHop(ctx, runID, frontier, kinds, minConf, dir, visit)
	}
	if g.useCSR && g.runID == 0 && g.afterLevel == nil {
		c, err := g.csrFor(ctx, runID)
		if err != nil {
			return RouteSet{}, err
		}
		if c != nil {
			hops = func(ctx context.Context, frontier []int64, kinds []model.EdgeKind, dir edgeDir, visit func(hop) error) error {
				return c.forEachHop(ctx, frontier, kinds, minConf, dir, visit)
			}
		}
	}

	depthOf := map[int64]int{from: 0}
	preds := make(map[int64][]int64)
	// strength is, per discovered node, the best weakest-hop rank over its
	// shortest routes. The search is level-synchronous, so a node's value is
	// final before any hop out of it is read.
	strength := map[int64]int{from: model.ConfidenceExact.Rank()}
	frontier := []int64{from}
	found := false
	capped := false

	for depth := 1; depth <= maxDepth && len(frontier) > 0 && !found; depth++ {
		var next []int64

		visit := func(h hop) error {
			if exclude != nil && exclude(h.to) {
				return nil
			}
			via := min(strength[h.from], max(h.conf.Rank(), model.ConfidenceLow.Rank()))
			if d, ok := depthOf[h.to]; ok {
				if d == depth {
					preds[h.to] = append(preds[h.to], h.from)
					if via > strength[h.to] {
						strength[h.to] = via
					}
				}
				return nil
			}
			// Past the cap only the target is recorded, so memory stays
			// bounded while the level is still read for all of the target's
			// predecessors on it.
			if len(depthOf) >= nodeCap && h.to != to {
				capped = true
				return nil
			}
			depthOf[h.to] = depth
			strength[h.to] = via
			preds[h.to] = append(preds[h.to], h.from)
			next = append(next, h.to)
			if h.to == to {
				found = true
			}
			return nil
		}

		err := hops(ctx, frontier, kinds, dirOut, visit)
		if err == nil && len(kinds) == 0 {
			// A call to an interface method runs one of the methods that
			// implement it. IMPLEMENTS points concrete -> interface, so the
			// way from the call to the code that runs is that edge read the
			// other way. Without it every route that crosses an interface
			// (a store, a gateway, a notifier) ends at the interface and the
			// table behind it is "unreachable". Only when the caller named no
			// kinds: one who names them asked for exactly those.
			err = hops(ctx, frontier, []model.EdgeKind{model.EdgeImplements}, dirIn, visit)
		}
		if err != nil {
			return RouteSet{}, err
		}
		if g.afterLevel != nil {
			g.afterLevel(depth)
		}
		if err := ctx.Err(); err != nil {
			return RouteSet{}, err
		}
		if capped && !found {
			return RouteSet{}, fmt.Errorf("%w of %d symbols at depth %d without reaching the target; "+
				"a route may exist: narrow the search with edge kinds, a confidence floor or fewer hops",
				ErrPathsTruncated, nodeCap, depth)
		}
		frontier = next
	}

	if !found {
		return RouteSet{}, nil
	}
	total := countPaths(preds, from, to, MaxRouteCount)
	return RouteSet{
		Paths:     enumeratePaths(preds, from, to, maxPaths),
		Total:     total,
		Capped:    capped || total >= MaxRouteCount,
		Strongest: confidenceOfRank(strength[to]),
	}, nil
}

// confidenceOfRank is the confidence with the given rank, low for anything
// below it: an edge of unknown confidence is believed no more than a guess.
func confidenceOfRank(rank int) model.Confidence {
	for _, c := range floorOrder {
		if c.Rank() == rank {
			return c
		}
	}
	return model.ConfidenceLow
}

func enumeratePaths(preds map[int64][]int64, from, to int64, maxPaths int) [][]int64 {
	// Parallel edges (two kinds between the same pair) record the same
	// predecessor twice and would otherwise yield duplicate paths. Sorting also
	// fixes the output order, which would otherwise depend on row order.
	for node, list := range preds {
		sort.Slice(list, func(i, j int) bool { return list[i] < list[j] })
		preds[node] = compactSorted(list)
	}

	out := make([][]int64, 0, maxPaths)
	reversed := []int64{to}

	var walk func(node int64)
	walk = func(node int64) {
		if len(out) >= maxPaths {
			return
		}
		if node == from {
			path := make([]int64, len(reversed))
			for i, id := range reversed {
				path[len(reversed)-1-i] = id
			}
			out = append(out, path)
			return
		}
		for _, p := range preds[node] {
			reversed = append(reversed, p)
			walk(p)
			reversed = reversed[:len(reversed)-1]
			if len(out) >= maxPaths {
				return
			}
		}
	}
	walk(to)
	return out
}

// countPaths counts the routes from `from` to `to` in the layered DAG, each
// node's count saturating at limit so a dense graph cannot overflow or spin.
func countPaths(preds map[int64][]int64, from, to int64, limit int) int {
	memo := map[int64]int{from: 1}
	var count func(node int64) int
	count = func(node int64) int {
		if n, ok := memo[node]; ok {
			return n
		}
		seen := map[int64]bool{}
		n := 0
		for _, p := range preds[node] {
			if seen[p] {
				continue
			}
			seen[p] = true
			n = min(n+count(p), limit)
		}
		memo[node] = n
		return n
	}
	return count(to)
}

func compactSorted(ids []int64) []int64 {
	if len(ids) < 2 {
		return ids
	}
	n := 1
	for i := 1; i < len(ids); i++ {
		if ids[i] != ids[n-1] {
			ids[n] = ids[i]
			n++
		}
	}
	return ids[:n]
}

// MaxWaypoints bounds how many intermediate symbols one path query may name.
// Each waypoint is one more bounded search, so the bound keeps the query's
// cost a small multiple of a single path search.
const MaxWaypoints = 4

// PathsThrough returns up to maxPaths directed routes from `from` to `to` that
// pass through every waypoint, in order. Each leg is a shortest-path search
// with the same kinds, confidence floor and exclusions; legs are joined only
// where the result revisits no symbol, and the whole route must fit maxDepth.
// With no waypoints it is PathsMatching.
func (g *Graph) PathsThrough(
	ctx context.Context,
	from int64, waypoints []int64, to int64,
	maxPaths, maxDepth int,
	kinds []model.EdgeKind,
	minConf model.Confidence,
	exclude func(id int64) bool,
) ([][]int64, error) {
	if maxPaths <= 0 {
		maxPaths = DefaultMaxPaths
	}
	if maxDepth <= 0 {
		maxDepth = DefaultMaxDepth
	}
	shortest := func(ctx context.Context, a, b int64) (RouteSet, error) {
		return g.shortestRoutes(ctx, a, b, maxPaths, maxDepth, kinds, minConf, exclude)
	}
	return g.pathsThrough(ctx, from, waypoints, to, maxPaths, maxDepth, shortest)
}

// PathsThroughStrongest is PathsThrough with each leg searched as
// PathsStrongest searches: a leg takes a longer route when that route holds a
// higher confidence on every hop than any shortest one. stronger reports that
// some leg did, so the routes are not the shortest that exist. When the
// stronger legs cannot be joined (they revisit a symbol, or no longer fit
// maxDepth), the shortest legs are the answer, as PathsThrough gives it.
func (g *Graph) PathsThroughStrongest(
	ctx context.Context,
	from int64, waypoints []int64, to int64,
	maxPaths, maxDepth int,
	kinds []model.EdgeKind,
	minConf model.Confidence,
	exclude func(id int64) bool,
) (paths [][]int64, stronger bool, err error) {
	if maxPaths <= 0 {
		maxPaths = DefaultMaxPaths
	}
	if maxDepth <= 0 {
		maxDepth = DefaultMaxDepth
	}
	strongest := func(ctx context.Context, a, b int64) (RouteSet, error) {
		set, err := g.strongestRoutes(ctx, a, b, maxPaths, maxDepth, kinds, minConf, exclude)
		if set.Floor != "" {
			stronger = true
		}
		return set, err
	}
	paths, err = g.pathsThrough(ctx, from, waypoints, to, maxPaths, maxDepth, strongest)
	if err != nil || len(paths) > 0 || !stronger {
		return paths, stronger && len(paths) > 0, err
	}
	paths, err = g.PathsThrough(ctx, from, waypoints, to, maxPaths, maxDepth, kinds, minConf, exclude)
	return paths, false, err
}

func (g *Graph) pathsThrough(
	ctx context.Context,
	from int64, waypoints []int64, to int64,
	maxPaths, maxDepth int,
	legRoutes func(ctx context.Context, a, b int64) (RouteSet, error),
) ([][]int64, error) {
	if len(waypoints) > MaxWaypoints {
		return nil, fmt.Errorf("graph: %d waypoints, at most %d", len(waypoints), MaxWaypoints)
	}
	if maxPaths <= 0 {
		maxPaths = DefaultMaxPaths
	}
	if maxDepth <= 0 {
		maxDepth = DefaultMaxDepth
	}
	stops := append(append([]int64{from}, waypoints...), to)
	routes := [][]int64{{from}}
	for i := 1; i < len(stops); i++ {
		if stops[i] == stops[i-1] {
			continue
		}
		set, err := legRoutes(ctx, stops[i-1], stops[i])
		leg := set.Paths
		if err != nil || len(leg) == 0 {
			return nil, err
		}
		var next [][]int64
		for _, r := range routes {
			seen := make(map[int64]bool, len(r))
			for _, id := range r {
				seen[id] = true
			}
			for _, l := range leg {
				if len(r)+len(l)-2 > maxDepth {
					continue
				}
				cycle := false
				for _, id := range l[1:] {
					if seen[id] {
						cycle = true
						break
					}
				}
				if cycle {
					continue
				}
				joined := make([]int64, 0, len(r)+len(l)-1)
				joined = append(append(joined, r...), l[1:]...)
				next = append(next, joined)
				if len(next) >= maxPaths {
					break
				}
			}
			if len(next) >= maxPaths {
				break
			}
		}
		if len(next) == 0 {
			return nil, nil
		}
		routes = next
	}
	return routes, nil
}
