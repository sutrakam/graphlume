package graph

// Differential test harness: the in-memory CSR walk (WithCSR, CSRGraph) must
// give the same answer as the SQL walk for any graph and any query, and the
// path entry points (Paths, PathsMatching, PathsMatchingVia, PathsThrough)
// must agree with each other and with a plain in-memory reference.
//
// Each seed generates a small graph (0-60 symbols, mixed edge kinds and
// confidences, isolated symbols, self-loops, cycles, parallel edges and hubs
// wide enough to cross the percentile floor), writes it into a real store, and
// runs random queries against:
//
//   - the SQL walk (New),
//   - the CSR walk behind a Graph (New with WithCSR),
//   - a CSRGraph built directly from the generated records (NewCSRGraph),
//   - a breadth-first reference written here, for the node set, depths and
//     pruned hubs of every walk the node cap did not cut short.
//
// Some seeds then write more edges into the committed run in place and move
// its mutation_seq, and re-run queries, so a stale snapshot or a stale
// memoised hub limit shows up as a disagreement.
//
// Running it:
//
//	go test ./internal/graph -run TestDifferential            # default seed count
//	GRAPHLUME_DIFF_SEEDS=5000 go test ./internal/graph -run TestDifferential
//	GRAPHLUME_DIFF_SEED=1234 go test ./internal/graph -run TestDifferential -v
//
// A failure names the seed and the query, prints the graph, and replays with
// GRAPHLUME_DIFF_SEED.
//
// Deliberate differences the harness accepts:
//
//   - A CSRGraph built with NewCSRGraph ignores engine.edge_correctness: the
//     per-floor passes live in Graph.Traverse (floors.go), so the direct
//     snapshot is compared only with the switch off.
//   - With engine.edge_correctness on, Node.Depth is the strongest floor's
//     route rather than the fewest hops (documented on Traverse), so the
//     reference checks only the node set and pruned hub ids there.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// diffDefaultSeeds keeps the default run well under ten seconds.
const diffDefaultSeeds = 80

// diffMaxFailures stops a long run after this many failing seeds.
const diffMaxFailures = 5

var diffKinds = []model.EdgeKind{
	model.EdgeCalls, model.EdgeCalls, model.EdgeReferences, model.EdgeImplements,
	model.EdgeImports, model.EdgeContains, "X_UNKNOWN_KIND",
}

var diffConfs = []model.Confidence{
	model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow,
}

// diffGraph is one generated graph: every symbol id (isolated ones included)
// and the edges between them.
type diffGraph struct {
	nodes    []int64
	isolated []int64
	edges    []tedge
}

func (dg diffGraph) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d symbols %v, isolated %v, %d edges:", len(dg.nodes), dg.nodes, dg.isolated, len(dg.edges))
	for _, ed := range dg.edges {
		fmt.Fprintf(&b, " %d->%d/%s/%s", ed.src, ed.dst, ed.kind, ed.conf)
	}
	return b.String()
}

func genDiffGraph(r *rand.Rand) diffGraph {
	n := r.IntN(61)
	var dg diffGraph
	used := map[int64]bool{}
	for len(dg.nodes) < n {
		id := int64(1 + r.IntN(3*n+1))
		if !used[id] {
			used[id] = true
			dg.nodes = append(dg.nodes, id)
		}
	}
	if n == 0 {
		return dg
	}
	// Up to three isolated symbols take part in no edge.
	connected := dg.nodes
	if k := r.IntN(4); k > 0 && k < n {
		dg.isolated = append(dg.isolated, dg.nodes[:k]...)
		connected = dg.nodes[k:]
	}
	pick := func() int64 { return connected[r.IntN(len(connected))] }
	edge := func(src, dst int64) tedge {
		return tedge{src: src, dst: dst, kind: diffKinds[r.IntN(len(diffKinds))], conf: diffConfs[r.IntN(len(diffConfs))]}
	}

	m := r.IntN(3*len(connected) + 1)
	for i := 0; i < m; i++ {
		src, dst := pick(), pick()
		if r.IntN(10) == 0 {
			dst = src // self-loop
		}
		dg.edges = append(dg.edges, edge(src, dst))
	}
	// A cycle or two.
	for c := r.IntN(3); c > 0; c-- {
		length := 2 + r.IntN(4)
		ring := make([]int64, length)
		for i := range ring {
			ring[i] = pick()
		}
		for i := range ring {
			dg.edges = append(dg.edges, edge(ring[i], ring[(i+1)%length]))
		}
	}
	// Hubs, some wider than minHubDegree so percentile limits can prune.
	// Parallel edges are allowed: evidence lines keep the rows distinct.
	for h := r.IntN(3); h > 0; h-- {
		hub := pick()
		fan := r.IntN(130)
		mode := r.IntN(3)
		for i := 0; i < fan; i++ {
			switch {
			case mode == 0 || (mode == 2 && i%2 == 0):
				dg.edges = append(dg.edges, edge(hub, pick()))
			default:
				dg.edges = append(dg.edges, edge(pick(), hub))
			}
		}
	}
	return dg
}

// insertDiffEdges writes edges with evidence lines starting at firstLine, so
// a later batch never collides with an earlier one on the UNIQUE key.
func insertDiffEdges(tb testing.TB, db *store.DB, runID int64, firstLine int, edges []tedge) {
	tb.Helper()
	ctx := context.Background()
	inTx(tb, db, func(tx *sql.Tx) error {
		st, err := tx.PrepareContext(ctx, `
			INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence,
			                   evidence_file, evidence_line, evidence_col, source)
			VALUES (?,?,?,?,?,'a.go',?,0,?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		for i, ed := range edges {
			source := model.SourceSourceCode
			if ed.conf == model.ConfidenceExact {
				source = model.SourceCompiler
			}
			if _, err := st.ExecContext(ctx, runID, ed.src, ed.dst, string(ed.kind), string(ed.conf),
				firstLine+i, string(source)); err != nil {
				return fmt.Errorf("edge %d->%d: %w", ed.src, ed.dst, err)
			}
		}
		return nil
	})
}

func genDiffQuery(r *rand.Rand, dg diffGraph) Query {
	var q Query
	anyNode := func() int64 {
		if len(dg.nodes) == 0 || r.IntN(8) == 0 {
			return 900_000 + int64(r.IntN(5)) // unknown id
		}
		return dg.nodes[r.IntN(len(dg.nodes))]
	}
	switch r.IntN(8) {
	case 0: // empty
	case 1, 2, 3:
		q.Roots = []int64{anyNode()}
	case 4:
		if len(dg.isolated) > 0 {
			q.Roots = []int64{dg.isolated[r.IntN(len(dg.isolated))]}
		} else {
			q.Roots = []int64{anyNode()}
		}
	default:
		for k := 2 + r.IntN(4); k > 0; k-- {
			q.Roots = append(q.Roots, anyNode())
		}
		if r.IntN(2) == 0 {
			q.Roots = append(q.Roots, q.Roots[0]) // duplicate
		}
	}
	switch x := r.IntN(20); x {
	case 0:
		q.Direction = Direction(3)
	case 1:
		q.Direction = Direction(-1)
	default:
		q.Direction = Direction(x % 3)
	}
	if r.IntN(2) == 0 {
		for k := 1 + r.IntN(3); k > 0; k-- {
			q.Kinds = append(q.Kinds, diffKinds[r.IntN(len(diffKinds))])
		}
		if r.IntN(6) == 0 {
			q.Kinds = append(q.Kinds, "NO_SUCH_KIND")
		}
	}
	switch x := r.IntN(12); {
	case x < 5:
	case x == 5:
		q.MinConfidence = "bogus"
	default:
		q.MinConfidence = diffConfs[x%4]
	}
	q.MaxDepth = r.IntN(7) - 1
	if r.IntN(3) > 0 {
		q.MaxNodes = r.IntN(72) - 1
	}
	if r.IntN(2) == 0 {
		limits := []int{-3, -1, 1, 2, 3, 4, 6, 8, 30, 50, 51, 60, 80, 130}
		q.HubDegreeLimit = limits[r.IntN(len(limits))]
	}
	if r.IntN(5) < 2 {
		pcts := []float64{0.5, 0.9, 0.95, 0.99, 1, r.Float64(), math.NaN(), math.Inf(1), 1.5, -0.2, 1e-9}
		q.HubPercentile = pcts[r.IntN(len(pcts))]
	}
	return q
}

// errClass reduces an error to what both walks must agree on.
func errClass(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, ErrPathsTruncated):
		return "paths-truncated"
	case strings.Contains(err.Error(), "invalid direction"):
		return "invalid-direction"
	case strings.Contains(err.Error(), "percentile"):
		return "bad-percentile"
	case strings.Contains(err.Error(), "waypoints"):
		return "too-many-waypoints"
	default:
		return "other: " + err.Error()
	}
}

// normResult renders a Result so two answers compare as strings and print as
// a readable diff. Node order is the Result's own (both walks sort the same
// way), and the unexported cost is included: it decides that order.
func normResult(res Result) string {
	var b strings.Builder
	for _, n := range res.Nodes {
		fmt.Fprintf(&b, "%d@%d/%s/%s/c%d ", n.SymbolID, n.Depth, n.Via, n.Confidence, n.cost)
	}
	fmt.Fprintf(&b, "| truncated=%v %q | hubs=", res.Truncated, res.TruncatedReason)
	for _, h := range res.PrunedHubs {
		fmt.Fprintf(&b, "%d@%d/deg%d ", h.SymbolID, h.Depth, h.Degree)
	}
	return b.String()
}

func describeQuery(q Query) string {
	return fmt.Sprintf("Roots=%v Dir=%d Kinds=%v MinConf=%q MaxDepth=%d MaxNodes=%d HubDegreeLimit=%d HubPercentile=%v",
		q.Roots, int(q.Direction), q.Kinds, q.MinConfidence, q.MaxDepth, q.MaxNodes, q.HubDegreeLimit, q.HubPercentile)
}

// refEdges are the generated edges the query's kind and confidence filters
// admit, with the SQL walk's reading of the filters: an unset or unknown
// confidence floor filters nothing.
func refAdmits(q Query, ed tedge) bool {
	if len(q.Kinds) > 0 {
		ok := false
		for _, k := range q.Kinds {
			if k == ed.kind {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if q.MinConfidence.Valid() && ed.conf.Rank() < q.MinConfidence.Rank() {
		return false
	}
	return true
}

// refWalk is the breadth-first reference: node depths (fewest hops) and the
// pruned hubs with their degrees, for a walk the node cap does not cut short.
// It returns ok=false when the query is invalid or has no effective walk.
func refWalk(edges []tedge, q Query) (depth map[int64]int, hubs map[int64]int, ok bool) {
	if q.Direction < Outgoing || q.Direction > Both || len(q.Roots) == 0 {
		return nil, nil, false
	}
	if checkHubPercentile(q.HubPercentile) != nil && q.HubDegreeLimit <= 0 {
		return nil, nil, false
	}
	maxDepth := q.MaxDepth
	if maxDepth <= 0 {
		maxDepth = DefaultMaxDepth
	}
	adj := map[int64][]int64{}
	deg := map[int64]int{}
	for _, ed := range edges {
		if !refAdmits(q, ed) {
			continue
		}
		if q.Direction == Outgoing || q.Direction == Both {
			adj[ed.src] = append(adj[ed.src], ed.dst)
			deg[ed.src]++
		}
		if q.Direction == Incoming || q.Direction == Both {
			adj[ed.dst] = append(adj[ed.dst], ed.src)
			deg[ed.dst]++
		}
	}
	limit := 0
	switch {
	case q.HubDegreeLimit > 0:
		limit = q.HubDegreeLimit
	case q.HubPercentile != 0:
		var degs []int
		for _, d := range deg {
			degs = append(degs, d)
		}
		sort.Ints(degs)
		if len(degs) > 0 {
			rank := int(float64(len(degs)) * q.HubPercentile)
			rank = max(1, min(rank, len(degs)))
			limit = degs[rank-1]
		}
		limit = max(limit, minHubDegree)
	}

	roots := map[int64]bool{}
	depth = map[int64]int{}
	hubs = map[int64]int{}
	var frontier []int64
	for _, rt := range q.Roots {
		if !roots[rt] {
			roots[rt] = true
			depth[rt] = 0
			frontier = append(frontier, rt)
		}
	}
	for d := 0; d < maxDepth && len(frontier) > 0; d++ {
		var next []int64
		for _, u := range frontier {
			if limit > 0 && !roots[u] && deg[u] > limit {
				hubs[u] = deg[u]
				continue
			}
			for _, v := range adj[u] {
				if _, seen := depth[v]; !seen {
					depth[v] = d + 1
					next = append(next, v)
				}
			}
		}
		frontier = next
	}
	return depth, hubs, true
}

// checkAgainstRef compares a walk with the breadth-first reference when the
// node cap did not cut it short.
func checkAgainstRef(edges []tedge, q Query, res Result, floors bool) string {
	if strings.Contains(res.TruncatedReason, "node limit") {
		return ""
	}
	depth, hubs, ok := refWalk(edges, q)
	if !ok {
		return ""
	}
	if len(res.Nodes) != len(depth) {
		return fmt.Sprintf("reference reaches %d node(s) %v, walk returned %d", len(depth), depth, len(res.Nodes))
	}
	for _, n := range res.Nodes {
		d, in := depth[n.SymbolID]
		if !in {
			return fmt.Sprintf("node %d is not reachable in the reference %v", n.SymbolID, depth)
		}
		if !floors && d != n.Depth {
			return fmt.Sprintf("node %d at depth %d, reference depth %d", n.SymbolID, n.Depth, d)
		}
	}
	if len(res.PrunedHubs) != len(hubs) {
		return fmt.Sprintf("reference prunes %v, walk pruned %+v", hubs, res.PrunedHubs)
	}
	for _, h := range res.PrunedHubs {
		d, in := hubs[h.SymbolID]
		if !in || d != h.Degree {
			return fmt.Sprintf("pruned hub %+v, reference hubs %v", h, hubs)
		}
		if !floors && h.Depth != depth[h.SymbolID] {
			return fmt.Sprintf("pruned hub %+v, reference depth %d", h, depth[h.SymbolID])
		}
	}
	return ""
}

// refPaths is the reference for one PathsMatchingVia leg with via 0: every
// shortest route within maxDepth, in the order enumeratePaths gives them (the
// reversed route, compared id by id), cut to maxPaths.
func refPaths(edges []tedge, from, to int64, maxPaths, maxDepth int, kinds []model.EdgeKind, minConf model.Confidence, exclude map[int64]bool) [][]int64 {
	if from == to {
		return [][]int64{{from}}
	}
	q := Query{Kinds: kinds, MinConfidence: minConf}
	adj := map[int64][]int64{}
	for _, ed := range edges {
		if !refAdmits(q, ed) {
			continue
		}
		adj[ed.src] = append(adj[ed.src], ed.dst)
		// With no kinds named, IMPLEMENTS is also read backwards.
		if len(kinds) == 0 && ed.kind == model.EdgeImplements {
			adj[ed.dst] = append(adj[ed.dst], ed.src)
		}
	}
	dist := map[int64]int{from: 0}
	preds := map[int64][]int64{}
	frontier := []int64{from}
	for d := 1; d <= maxDepth && len(frontier) > 0; d++ {
		var next []int64
		for _, u := range frontier {
			for _, v := range adj[u] {
				if exclude[v] {
					continue
				}
				if dv, seen := dist[v]; seen {
					if dv == d {
						preds[v] = append(preds[v], u)
					}
					continue
				}
				dist[v] = d
				preds[v] = append(preds[v], u)
				next = append(next, v)
			}
		}
		if _, found := dist[to]; found {
			break
		}
		frontier = next
	}
	if _, found := dist[to]; !found {
		return nil
	}
	var all [][]int64
	var walk func(node int64, rev []int64)
	walk = func(node int64, rev []int64) {
		if node == from {
			all = append(all, append([]int64(nil), rev...))
			return
		}
		seen := map[int64]bool{}
		for _, p := range preds[node] {
			if !seen[p] {
				seen[p] = true
				walk(p, append(rev, p))
			}
		}
	}
	walk(to, []int64{to})
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i], all[j]
		for k := 0; k < len(a) && k < len(b); k++ {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return len(a) < len(b)
	})
	if len(all) > maxPaths {
		all = all[:maxPaths]
	}
	for _, rev := range all {
		for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
			rev[i], rev[j] = rev[j], rev[i]
		}
	}
	return all
}

// refThrough joins reference legs the way PathsThrough documents: legs are
// joined only where the route revisits no symbol, and the whole route fits
// maxDepth.
func refThrough(edges []tedge, stops []int64, maxPaths, maxDepth int, kinds []model.EdgeKind, minConf model.Confidence, exclude map[int64]bool) [][]int64 {
	routes := [][]int64{{stops[0]}}
	for i := 1; i < len(stops); i++ {
		if stops[i] == stops[i-1] {
			continue
		}
		leg := refPaths(edges, stops[i-1], stops[i], maxPaths, maxDepth, kinds, minConf, exclude)
		if len(leg) == 0 {
			return nil
		}
		var next [][]int64
	join:
		for _, rt := range routes {
			seen := map[int64]bool{}
			for _, id := range rt {
				seen[id] = true
			}
			for _, l := range leg {
				if len(rt)+len(l)-2 > maxDepth {
					continue
				}
				cycle := false
				for _, id := range l[1:] {
					cycle = cycle || seen[id]
				}
				if cycle {
					continue
				}
				next = append(next, append(append([]int64(nil), rt...), l[1:]...))
				if len(next) >= maxPaths {
					break join
				}
			}
		}
		if len(next) == 0 {
			return nil
		}
		routes = next
	}
	return routes
}

func normPaths(p [][]int64) string {
	if len(p) == 0 {
		return "[]"
	}
	return fmt.Sprint(p)
}

// diffSeeds returns the seeds to run: GRAPHLUME_DIFF_SEED replays one,
// GRAPHLUME_DIFF_SEEDS sets how many, otherwise diffDefaultSeeds (fewer
// under -short).
func diffSeeds(t *testing.T) []uint64 {
	t.Helper()
	if s := os.Getenv("GRAPHLUME_DIFF_SEED"); s != "" {
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			t.Fatalf("GRAPHLUME_DIFF_SEED=%q: %v", s, err)
		}
		return []uint64{v}
	}
	n := diffDefaultSeeds
	if testing.Short() {
		n = 30
	}
	if s := os.Getenv("GRAPHLUME_DIFF_SEEDS"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil || v <= 0 {
			t.Fatalf("GRAPHLUME_DIFF_SEEDS=%q: want a positive integer", s)
		}
		n = v
	}
	out := make([]uint64, n)
	for i := range out {
		out[i] = uint64(i) + 1
	}
	return out
}

// TestDifferentialTraverse: the SQL walk, the CSR walk behind a Graph, a
// CSRGraph built from the same records, and the breadth-first reference agree
// on random graphs and queries.
func TestDifferentialTraverse(t *testing.T) {
	failures := 0
	var st diffStats
	defer func() { t.Logf("exercised: %+v", st) }()
	for _, seed := range diffSeeds(t) {
		if msg := runTraverseSeed(t, seed, &st); msg != "" {
			t.Errorf("seed %d (replay: GRAPHLUME_DIFF_SEED=%d go test ./internal/graph -run TestDifferentialTraverse): %s",
				seed, seed, msg)
			failures++
			if failures >= diffMaxFailures {
				t.Fatalf("stopping after %d failing seeds", failures)
			}
		}
	}
}

// diffStats counts what the random queries exercised, so a run shows the
// harness reached hub pruning, the node cap and the error paths.
type diffStats struct {
	Queries, Errors, NodeCapped, DepthCapped, HubPruned, PercentilePruned, Floors, Mutated int
}

func (st *diffStats) note(q Query, res Result, err error, floors bool) {
	st.Queries++
	if floors {
		st.Floors++
	}
	if err != nil {
		st.Errors++
		return
	}
	if strings.Contains(res.TruncatedReason, "node limit") {
		st.NodeCapped++
	}
	if strings.Contains(res.TruncatedReason, "depth limit") {
		st.DepthCapped++
	}
	if len(res.PrunedHubs) > 0 {
		st.HubPruned++
		if q.HubDegreeLimit <= 0 {
			st.PercentilePruned++
		}
	}
}

func runTraverseSeed(t *testing.T, seed uint64, st *diffStats) string {
	t.Helper()
	ctx := context.Background()
	r := rand.New(rand.NewPCG(seed, 0x5eed))
	dg := genDiffGraph(r)

	sqlGraph := build(t, nil, dg.nodes...)
	runID, err := sqlGraph.run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	insertDiffEdges(t, sqlGraph.db, runID, 1, dg.edges)
	csrGraph := New(sqlGraph.db, WithCSR())
	edges := append([]tedge(nil), dg.edges...)

	direct := func() *CSRGraph {
		recs := make([]EdgeRecord, len(edges))
		for i, ed := range edges {
			recs[i] = EdgeRecord{SrcID: ed.src, DstID: ed.dst, Kind: ed.kind, Confidence: ed.conf}
		}
		c, err := NewCSRGraph(runID, recs)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	snap := direct()

	var history []Query
	compare := func(i int, q Query) string {
		floors := r.IntN(4) == 0
		restore := engine.SwapEdgeCorrectness(floors)
		defer restore()

		want, werr := sqlGraph.Traverse(ctx, q)
		got, gerr := csrGraph.Traverse(ctx, q)
		st.note(q, want, werr, floors)
		where := func() string {
			return fmt.Sprintf("query %d {%s} edge_correctness=%v\ngraph: %s", i, describeQuery(q), floors, dg)
		}
		if errClass(werr) != errClass(gerr) {
			return fmt.Sprintf("%s\nerror: sql %v, csr %v", where(), werr, gerr)
		}
		if werr != nil {
			return ""
		}
		if a, b := normResult(want), normResult(got); a != b {
			return fmt.Sprintf("%s\nsql: %s\ncsr: %s", where(), a, b)
		}
		if !floors {
			d, derr := snap.Traverse(ctx, q)
			if errClass(derr) != errClass(werr) {
				return fmt.Sprintf("%s\nerror: sql %v, NewCSRGraph %v", where(), werr, derr)
			}
			if a, b := normResult(want), normResult(d); a != b {
				return fmt.Sprintf("%s\nsql:         %s\nNewCSRGraph: %s", where(), a, b)
			}
		}
		if msg := checkAgainstRef(edges, q, want, floors); msg != "" {
			return fmt.Sprintf("%s\nsql: %s\nreference: %s", where(), normResult(want), msg)
		}
		return ""
	}

	for i := 0; i < 30; i++ {
		q := genDiffQuery(r, dg)
		// Re-ask an earlier query now and then: memoised hub limits and the
		// snapshot must not change the answer.
		if len(history) > 0 && r.IntN(6) == 0 {
			q = history[r.IntN(len(history))]
		}
		history = append(history, q)
		if msg := compare(i, q); msg != "" {
			return msg
		}
	}

	// Write more edges into the committed run in place, delete some, and move
	// its mutation_seq: the snapshot and the memoised limits must follow.
	if len(dg.nodes) > 0 && r.IntN(3) == 0 {
		more := genDiffGraph(r)
		var extra []tedge
		for _, ed := range more.edges {
			src := dg.nodes[int(ed.src)%len(dg.nodes)]
			dst := dg.nodes[int(ed.dst)%len(dg.nodes)]
			extra = append(extra, tedge{src: src, dst: dst, kind: ed.kind, conf: ed.conf})
		}
		insertDiffEdges(t, sqlGraph.db, runID, len(edges)+1, extra)
		edges = append(edges, extra...)
		// Delete about a quarter of all edges as well. Edge i was written
		// with evidence line i+1.
		var kept []tedge
		for i, ed := range edges {
			if r.IntN(4) == 0 {
				if _, err := sqlGraph.db.ExecContext(ctx,
					`DELETE FROM edges_v WHERE index_run_id = ? AND evidence_line = ?`, runID, i+1); err != nil {
					t.Fatal(err)
				}
				continue
			}
			kept = append(kept, ed)
		}
		edges = kept
		if _, err := sqlGraph.db.ExecContext(ctx,
			`UPDATE index_runs SET mutation_seq = mutation_seq + 1 WHERE id = ?`, runID); err != nil {
			t.Fatal(err)
		}
		st.Mutated++
		dg.edges = edges
		snap = direct()
		for i, q := range history {
			if msg := compare(100+i, q); msg != "" {
				return "after an in-place write: " + msg
			}
		}
	}
	return ""
}

// TestDifferentialPaths: Paths, PathsMatching, PathsMatchingVia and
// PathsThrough agree with each other where they answer the same question,
// and with the reference shortest-path enumeration. A Graph with a small node
// cap either gives the reference answer or reports ErrPathsTruncated.
func TestDifferentialPaths(t *testing.T) {
	failures := 0
	for _, seed := range diffSeeds(t) {
		if msg := runPathsSeed(t, seed); msg != "" {
			t.Errorf("seed %d (replay: GRAPHLUME_DIFF_SEED=%d go test ./internal/graph -run TestDifferentialPaths): %s",
				seed, seed, msg)
			failures++
			if failures >= diffMaxFailures {
				t.Fatalf("stopping after %d failing seeds", failures)
			}
		}
	}
}

func runPathsSeed(t *testing.T, seed uint64) string {
	t.Helper()
	ctx := context.Background()
	r := rand.New(rand.NewPCG(seed, 0x9a7f))
	dg := genDiffGraph(r)

	g := build(t, nil, dg.nodes...)
	runID, err := g.run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	insertDiffEdges(t, g.db, runID, 1, dg.edges)
	capped := New(g.db)
	capped.pathsCap = 1 + r.IntN(8)

	anyNode := func() int64 {
		if len(dg.nodes) == 0 || r.IntN(10) == 0 {
			return 900_000
		}
		return dg.nodes[r.IntN(len(dg.nodes))]
	}

	for i := 0; i < 20; i++ {
		from, to := anyNode(), anyNode()
		if r.IntN(8) == 0 {
			to = from
		}
		maxPaths := r.IntN(8) - 1
		maxDepth := r.IntN(7) - 1
		var kinds []model.EdgeKind
		if r.IntN(2) == 0 {
			for k := 1 + r.IntN(2); k > 0; k-- {
				kinds = append(kinds, diffKinds[r.IntN(len(diffKinds))])
			}
		}
		var minConf model.Confidence
		if x := r.IntN(8); x < 4 {
			minConf = diffConfs[x]
		} else if x == 4 {
			minConf = "bogus"
		}
		excl := map[int64]bool{}
		var exclude func(int64) bool
		if r.IntN(3) == 0 {
			for k := 1 + r.IntN(3); k > 0; k-- {
				excl[anyNode()] = true
			}
			exclude = func(id int64) bool { return excl[id] }
		}
		var waypoints []int64
		for k := r.IntN(4); k > 0; k-- {
			waypoints = append(waypoints, anyNode())
		}
		if r.IntN(12) == 0 {
			waypoints = append(waypoints, 1, 2, 3, 4, 5) // over MaxWaypoints
		}

		mp, md := maxPaths, maxDepth
		if mp <= 0 {
			mp = DefaultMaxPaths
		}
		if md <= 0 {
			md = DefaultMaxDepth
		}
		where := func() string {
			return fmt.Sprintf("query %d from=%d to=%d waypoints=%v maxPaths=%d maxDepth=%d kinds=%v minConf=%q exclude=%v cap=%d\ngraph: %s",
				i, from, to, waypoints, maxPaths, maxDepth, kinds, minConf, excl, capped.pathsCap, dg)
		}

		ref := normPaths(refPaths(dg.edges, from, to, mp, md, kinds, minConf, excl))
		type answer struct {
			name string
			p    [][]int64
			err  error
		}
		var plain []answer
		p, err := g.PathsMatching(ctx, from, to, maxPaths, maxDepth, kinds, minConf, exclude)
		plain = append(plain, answer{"PathsMatching", p, err})
		p, err = g.PathsMatchingVia(ctx, from, 0, to, maxPaths, maxDepth, kinds, minConf, exclude)
		plain = append(plain, answer{"PathsMatchingVia(0)", p, err})
		p, err = g.PathsThrough(ctx, from, nil, to, maxPaths, maxDepth, kinds, minConf, exclude)
		plain = append(plain, answer{"PathsThrough(nil)", p, err})
		if len(kinds) == 0 && minConf == "" && exclude == nil {
			p, err = g.Paths(ctx, from, to, maxPaths, maxDepth)
			plain = append(plain, answer{"Paths", p, err})
		}
		for _, a := range plain {
			if a.err != nil || normPaths(a.p) != ref {
				return fmt.Sprintf("%s\n%s = %s, %v; reference %s", where(), a.name, normPaths(a.p), a.err, ref)
			}
		}
		p, err = capped.PathsMatching(ctx, from, to, maxPaths, maxDepth, kinds, minConf, exclude)
		if err != nil && !errors.Is(err, ErrPathsTruncated) {
			return fmt.Sprintf("%s\ncapped PathsMatching error %v", where(), err)
		}
		if err == nil && normPaths(p) != ref {
			return fmt.Sprintf("%s\ncapped PathsMatching = %s; reference %s", where(), normPaths(p), ref)
		}

		// One waypoint: PathsMatchingVia and PathsThrough answer the same
		// question.
		if len(waypoints) > 0 {
			via := waypoints[0]
			stops := []int64{from, via, to}
			ref1 := normPaths(refThrough(dg.edges, stops, mp, md, kinds, minConf, excl))
			pv, verr := g.PathsMatchingVia(ctx, from, via, to, maxPaths, maxDepth, kinds, minConf, exclude)
			pt, terr := g.PathsThrough(ctx, from, []int64{via}, to, maxPaths, maxDepth, kinds, minConf, exclude)
			if verr != nil || terr != nil || normPaths(pv) != ref1 || normPaths(pt) != ref1 {
				return fmt.Sprintf("%s\nvia %d: PathsMatchingVia = %s, %v; PathsThrough = %s, %v; reference %s",
					where(), via, normPaths(pv), verr, normPaths(pt), terr, ref1)
			}
		}

		pt, terr := g.PathsThrough(ctx, from, waypoints, to, maxPaths, maxDepth, kinds, minConf, exclude)
		if len(waypoints) > MaxWaypoints {
			if errClass(terr) != "too-many-waypoints" {
				return fmt.Sprintf("%s\nPathsThrough accepted %d waypoints: %v", where(), len(waypoints), terr)
			}
			continue
		}
		stops := append(append([]int64{from}, waypoints...), to)
		refN := normPaths(refThrough(dg.edges, stops, mp, md, kinds, minConf, excl))
		if terr != nil || normPaths(pt) != refN {
			return fmt.Sprintf("%s\nPathsThrough = %s, %v; reference %s", where(), normPaths(pt), terr, refN)
		}
		if msg := checkRoutes(dg.edges, pt, stops, md, kinds, minConf, excl); msg != "" {
			return fmt.Sprintf("%s\nPathsThrough = %s: %s", where(), normPaths(pt), msg)
		}
	}
	return ""
}

// checkRoutes checks properties every returned route must have regardless of
// the reference: it starts and ends where asked, visits the stops in order,
// revisits no symbol, fits maxDepth, avoids excluded symbols, and each step is
// an admitted edge (or an IMPLEMENTS edge read backwards when no kinds were
// named).
func checkRoutes(edges []tedge, routes [][]int64, stops []int64, maxDepth int, kinds []model.EdgeKind, minConf model.Confidence, excl map[int64]bool) string {
	q := Query{Kinds: kinds, MinConfidence: minConf}
	step := map[[2]int64]bool{}
	for _, ed := range edges {
		if refAdmits(q, ed) {
			step[[2]int64{ed.src, ed.dst}] = true
			if len(kinds) == 0 && ed.kind == model.EdgeImplements {
				step[[2]int64{ed.dst, ed.src}] = true
			}
		}
	}
	for _, rt := range routes {
		if rt[0] != stops[0] || rt[len(rt)-1] != stops[len(stops)-1] {
			return fmt.Sprintf("route %v does not run %d to %d", rt, stops[0], stops[len(stops)-1])
		}
		if len(rt)-1 > maxDepth {
			return fmt.Sprintf("route %v is longer than %d hops", rt, maxDepth)
		}
		seen := map[int64]bool{}
		next := 1
		for i, id := range rt {
			if seen[id] {
				return fmt.Sprintf("route %v revisits %d", rt, id)
			}
			seen[id] = true
			if i > 0 && excl[id] {
				return fmt.Sprintf("route %v crosses excluded %d", rt, id)
			}
			if i > 0 && !step[[2]int64{rt[i-1], id}] {
				return fmt.Sprintf("route %v steps %d->%d with no admitted edge", rt, rt[i-1], id)
			}
			for next < len(stops)-1 && stops[next] == id {
				next++
			}
		}
		if next < len(stops)-1 {
			return fmt.Sprintf("route %v misses waypoint %d", rt, stops[next])
		}
	}
	return ""
}

// TestDifferentialWideFrontier: a frontier wider than maxSQLVars makes the
// SQL walk split its edge and degree reads into several statements; the CSR
// walk reads in one pass. Both, and the reference, must still agree.
func TestDifferentialWideFrontier(t *testing.T) {
	ctx := context.Background()
	r := rand.New(rand.NewPCG(7, 0x31de))
	var edges []tedge
	for c := int64(0); c < 1200; c++ {
		child := 10 + c
		edges = append(edges, tedge{src: 1, dst: child, kind: diffKinds[r.IntN(len(diffKinds))], conf: diffConfs[r.IntN(len(diffConfs))]})
		for k := r.IntN(4); k > 0; k-- {
			dst := 10 + int64(r.IntN(1200)) + int64(r.IntN(2))*5000
			edges = append(edges, tedge{src: child, dst: dst, kind: diffKinds[r.IntN(len(diffKinds))], conf: diffConfs[r.IntN(len(diffConfs))]})
		}
	}
	// Two children wider than minHubDegree.
	for i := int64(0); i < 70; i++ {
		edges = append(edges, e(10, 20_000+i), e(11, 20_000+i))
	}
	nodes := map[int64]bool{}
	for _, ed := range edges {
		nodes[ed.src], nodes[ed.dst] = true, true
	}
	var list []int64
	for id := range nodes {
		list = append(list, id)
	}
	g := build(t, nil, list...)
	runID, err := g.run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	insertDiffEdges(t, g.db, runID, 1, edges)
	csrGraph := New(g.db, WithCSR())

	for i, q := range []Query{
		{Roots: []int64{1}, MaxDepth: 3, MaxNodes: 100_000},
		{Roots: []int64{1}, MaxDepth: 3, MaxNodes: 100_000, Direction: Both, HubDegreeLimit: 3},
		{Roots: []int64{1}, MaxDepth: 2, MaxNodes: 100_000, HubPercentile: 0.5},
		{Roots: []int64{1}, MaxDepth: 3, MaxNodes: 100_000, Direction: Both, HubPercentile: 0.99, MinConfidence: model.ConfidenceMedium},
		{Roots: []int64{1, 5010}, MaxDepth: 3, MaxNodes: 1500, Kinds: []model.EdgeKind{model.EdgeCalls, model.EdgeImports}},
		{Roots: []int64{5010, 5020}, MaxDepth: 4, MaxNodes: 100_000, Direction: Incoming, HubDegreeLimit: 2},
	} {
		want, werr := g.Traverse(ctx, q)
		got, gerr := csrGraph.Traverse(ctx, q)
		if werr != nil || gerr != nil {
			t.Fatalf("query %d {%s}: sql %v, csr %v", i, describeQuery(q), werr, gerr)
		}
		if a, b := normResult(want), normResult(got); a != b {
			t.Errorf("query %d {%s}: sql and csr disagree\nsql: %.2000s\ncsr: %.2000s", i, describeQuery(q), a, b)
		}
		if msg := checkAgainstRef(edges, q, want, false); msg != "" {
			t.Errorf("query %d {%s}: %.2000s", i, describeQuery(q), msg)
		}
	}
}
