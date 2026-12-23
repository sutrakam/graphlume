package graph

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/sutrakam/graphlume/pkg/model"
)

// CSREdge is one directed hop in the in-memory graph index.
//
// The kind and confidence are indices into the snapshot's kinds and confs
// tables (CSRGraph.Kind and CSRGraph.Confidence read them back), not the
// strings themselves: two string headers made an edge 40 bytes, and every
// edge is stored twice, once per direction. A run has a handful of kinds
// and confidences, so a byte each is room enough, and an edge is 8 bytes.
type CSREdge struct {
	Target int32
	kind   uint8
	conf   uint8
}

// EdgeRecord is a raw edge loaded from storage or memory.
type EdgeRecord struct {
	SrcID      int64
	DstID      int64
	Kind       model.EdgeKind
	Confidence model.Confidence
}

// CSRGraph is an in-memory Compressed Sparse Row graph for high-throughput traversals.
// It maps symbol IDs to dense contiguous 32-bit indices and stores edge arrays in
// flat contiguous slices, achieving sub-millisecond graph traversals over hundreds
// of thousands of edges with zero garbage-collector overhead.
type CSRGraph struct {
	runID int64

	// Symbol ID mapping
	idToNode map[int64]int32
	nodeToID []int64

	// Outgoing edges (forward direction)
	outOffsets []int32
	outEdges   []CSREdge

	// Incoming edges (reverse direction)
	inOffsets []int32
	inEdges   []CSREdge

	// kinds and confs are the tables CSREdge's indices point into.
	kinds []model.EdgeKind
	confs []model.Confidence

	// nodeFile is the file id of each node's symbol when the snapshot was
	// built, parallel to nodeToID; a patch drops the edges of the changed
	// files by it. Nil for a snapshot built from bare records, which is
	// never patched.
	nodeFile []int64

	// hubMu guards hubLimits, the percentile-derived hub limits resolved
	// against this snapshot, keyed by every query field that changes which
	// edges are counted. The snapshot never changes, so a limit stays valid
	// for its life; a new mutation of the run loads a new snapshot.
	hubMu     sync.Mutex
	hubLimits map[csrHubKey]int
}

// csrHubKey identifies one degree distribution of a snapshot: the same fields
// as hubLimitKey except the run, which a snapshot holds one of.
type csrHubKey struct {
	pct   float64
	dir   Direction
	kinds string
	conf  model.Confidence
}

// maxCSRIndex is the largest node or edge count a CSRGraph can hold: node
// indices and edge offsets are stored as int32 to halve the index's memory.
const maxCSRIndex = math.MaxInt32

// checkCSRBounds reports an error when a graph of this size cannot be indexed
// with int32 node ids and offsets, instead of letting the conversions wrap.
func checkCSRBounds(nodes, edges int) error {
	if edges > maxCSRIndex {
		return fmt.Errorf("csr: %d edges exceeds the int32 index limit of %d", edges, maxCSRIndex)
	}
	if nodes > maxCSRIndex {
		return fmt.Errorf("csr: %d nodes exceeds the int32 index limit of %d", nodes, maxCSRIndex)
	}
	return nil
}

// NewCSRGraph constructs an in-memory Compressed Sparse Row representation from a slice of edges.
// It returns an error if the graph is too large for int32 indexing.
func NewCSRGraph(runID int64, records []EdgeRecord) (*CSRGraph, error) {
	if err := checkCSRBounds(0, len(records)); err != nil {
		return nil, err
	}
	idToNode := make(map[int64]int32, len(records))
	initCap := len(records)
	if initCap > 65536 {
		initCap = 65536
	}
	nodeToID := make([]int64, 0, initCap)

	nodeOf := func(id int64) int32 {
		if idx, ok := idToNode[id]; ok {
			return idx
		}
		// Safe: the caller stops registering nodes once the count reaches
		// maxCSRIndex (see the loop below), so len(nodeToID) fits in int32.
		idx := int32(len(nodeToID)) //nolint:gosec // bounded by the maxCSRIndex check in the registration loop
		idToNode[id] = idx
		nodeToID = append(nodeToID, id)
		return idx
	}

	for _, e := range records {
		// Each edge can add two nodes; refuse before the index could wrap.
		if err := checkCSRBounds(len(nodeToID)+2, len(records)); err != nil {
			return nil, err
		}
		nodeOf(e.SrcID)
		nodeOf(e.DstID)
	}

	var tab edgeTables
	for _, e := range records {
		if _, err := tab.kindOf(e.Kind); err != nil {
			return nil, err
		}
		if _, err := tab.confOf(e.Confidence); err != nil {
			return nil, err
		}
	}

	numNodes := len(nodeToID)
	outDegree := make([]int32, numNodes)
	inDegree := make([]int32, numNodes)

	for _, e := range records {
		src := idToNode[e.SrcID]
		dst := idToNode[e.DstID]
		outDegree[src]++
		inDegree[dst]++
	}

	outOffsets := make([]int32, numNodes+1)
	inOffsets := make([]int32, numNodes+1)
	for i := 0; i < numNodes; i++ {
		outOffsets[i+1] = outOffsets[i] + outDegree[i]
		inOffsets[i+1] = inOffsets[i] + inDegree[i]
	}

	outEdges := make([]CSREdge, len(records))
	inEdges := make([]CSREdge, len(records))

	outCursor := make([]int32, numNodes)
	copy(outCursor, outOffsets[:numNodes])

	inCursor := make([]int32, numNodes)
	copy(inCursor, inOffsets[:numNodes])

	for _, e := range records {
		src := idToNode[e.SrcID]
		dst := idToNode[e.DstID]

		k, c := tab.kindIdx[e.Kind], tab.confIdx[e.Confidence]

		posOut := outCursor[src]
		outCursor[src]++
		outEdges[posOut] = CSREdge{Target: dst, kind: k, conf: c}

		posIn := inCursor[dst]
		inCursor[dst]++
		inEdges[posIn] = CSREdge{Target: src, kind: k, conf: c}
	}

	return &CSRGraph{
		runID:      runID,
		idToNode:   idToNode,
		nodeToID:   nodeToID,
		outOffsets: outOffsets,
		outEdges:   outEdges,
		inOffsets:  inOffsets,
		inEdges:    inEdges,
		kinds:      tab.kinds,
		confs:      tab.confs,
	}, nil
}

// edgeTables interns the kinds and confidences of a snapshot's edges into the
// byte-sized indices CSREdge stores.
type edgeTables struct {
	kinds   []model.EdgeKind
	confs   []model.Confidence
	kindIdx map[model.EdgeKind]uint8
	confIdx map[model.Confidence]uint8
}

func (t *edgeTables) kindOf(k model.EdgeKind) (uint8, error) {
	if i, ok := t.kindIdx[k]; ok {
		return i, nil
	}
	if len(t.kinds) >= 256 {
		return 0, fmt.Errorf("csr: more than 256 edge kinds")
	}
	if t.kindIdx == nil {
		t.kindIdx = map[model.EdgeKind]uint8{}
	}
	i := uint8(len(t.kinds)) //nolint:gosec // bounded by the 256 check above
	t.kindIdx[k] = i
	t.kinds = append(t.kinds, k)
	return i, nil
}

func (t *edgeTables) confOf(c model.Confidence) (uint8, error) {
	if i, ok := t.confIdx[c]; ok {
		return i, nil
	}
	if len(t.confs) >= 256 {
		return 0, fmt.Errorf("csr: more than 256 confidences")
	}
	if t.confIdx == nil {
		t.confIdx = map[model.Confidence]uint8{}
	}
	i := uint8(len(t.confs)) //nolint:gosec // bounded by the 256 check above
	t.confIdx[c] = i
	t.confs = append(t.confs, c)
	return i, nil
}

// Kind is the kind of an edge of this snapshot.
func (c *CSRGraph) Kind(e CSREdge) model.EdgeKind { return c.kinds[e.kind] }

// Confidence is the confidence of an edge of this snapshot.
func (c *CSRGraph) Confidence(e CSREdge) model.Confidence { return c.confs[e.conf] }

// edgeFilter is a query's kind and confidence filters resolved against a
// snapshot's tables once, so testing an edge is two array reads instead of a
// map lookup and two rank computations.
type edgeFilter struct {
	kindOK [256]bool
	confOK [256]bool
}

// filter resolves the filters with the semantics they have on strings: an
// empty kinds set admits every kind, an empty floor every confidence.
func (c *CSRGraph) filter(kinds map[model.EdgeKind]bool, minConf model.Confidence) *edgeFilter {
	f := &edgeFilter{}
	for i, k := range c.kinds {
		f.kindOK[i] = len(kinds) == 0 || kinds[k]
	}
	allowed := allowedConfidences(minConf)
	for i, cf := range c.confs {
		f.confOK[i] = allowed == nil || slices.Contains(allowed, cf)
	}
	return f
}

func (f *edgeFilter) admits(e CSREdge) bool { return f.kindOK[e.kind] && f.confOK[e.conf] }

// forEachHop is Graph.forEachHop read from the snapshot: the hops from ids in
// dir that pass the filters, with the SQL statement's filter semantics
// exactly (kind IN kinds when kinds is set; confidence IN
// allowedConfidences(minConf) when that is not nil), so a caller that can use
// either gets the same set of hops. Only the order differs: by node, then by
// load order, where SQL returns rows in index order.
func (c *CSRGraph) forEachHop(ctx context.Context, ids []int64, kinds []model.EdgeKind, minConf model.Confidence, dir edgeDir, visit func(hop) error) error {
	f := &edgeFilter{}
	for i, k := range c.kinds {
		f.kindOK[i] = len(kinds) == 0 || slices.Contains(kinds, k)
	}
	allowed := allowedConfidences(minConf)
	for i, cf := range c.confs {
		f.confOK[i] = allowed == nil || slices.Contains(allowed, cf)
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, ok := c.idToNode[id]
		if !ok {
			continue
		}
		edges := c.outEdges[c.outOffsets[n]:c.outOffsets[n+1]]
		if dir != dirOut {
			edges = c.inEdges[c.inOffsets[n]:c.inOffsets[n+1]]
		}
		if err := c.visitEdges(id, edges, f, visit); err != nil {
			return err
		}
	}
	return nil
}

// csrEdgeScans counts the scans of the run's edges LoadCSR runs.
var csrEdgeScans atomic.Int64

// loadedEdge is one edge held between LoadCSR's scan and its placement.
type loadedEdge struct {
	src, dst   int32
	kind, conf uint8 // indices into the per-load kinds / confs tables
}

// LoadCSR reads all edges for runID from the graph's database into an in-memory CSRGraph snapshot.
// It reads the edges in one scan: each row maps its ids to node indices, counts degrees
// and keeps a compact 12-byte record (node indices plus interned kind and confidence
// indices). After the scan the offsets are computed from the degrees and each record is
// placed into outEdges and inEdges; the records are then dropped. The transient cost is
// 12 bytes per edge instead of a second read of the table.
func (g *Graph) LoadCSR(ctx context.Context, runID int64) (*CSRGraph, error) {
	// Under a call's snapshot the load reads that snapshot (store.ReadTx).
	tx, end, err := g.db.ReadTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("csr: begin tx for run %d: %w", runID, err)
	}
	defer end()

	// Pre-size from the run's edge and symbol counts: growing the map and
	// slices from a guess rehashes and copies them several times on a large
	// run. A node is a symbol at an end of an edge, so there are at most as
	// many as either bound allows.
	var edgeHint, symHint int
	if err := tx.QueryRowContext(ctx, `
		SELECT (SELECT count(*) FROM edges WHERE index_run_id = ?1),
		       (SELECT count(*) FROM symbols WHERE index_run_id = ?1)`, runID).Scan(&edgeHint, &symHint); err != nil {
		return nil, fmt.Errorf("csr: count rows of run %d: %w", runID, err)
	}
	edgeHint = min(edgeHint, maxCSRIndex)
	nodeHint := min(symHint, 2*edgeHint, maxCSRIndex)

	// Kind names come from edge_kinds, read once. Through edges_v every edge
	// row ran a subquery for its kind's name (migration 0031) and the name
	// was then interned here again; the table has a handful of rows.
	kindName := make(map[int64]string)
	krows, err := tx.QueryContext(ctx, `SELECT id, name FROM edge_kinds`)
	if err != nil {
		return nil, fmt.Errorf("csr: read edge kinds: %w", err)
	}
	for krows.Next() {
		var id int64
		var name string
		if err := krows.Scan(&id, &name); err != nil {
			_ = krows.Close()
			return nil, fmt.Errorf("csr: scan edge kind: %w", err)
		}
		kindName[id] = name
	}
	if err := krows.Close(); err != nil {
		return nil, fmt.Errorf("csr: edge kinds: %w", err)
	}

	csrEdgeScans.Add(1)
	rows, err := tx.QueryContext(ctx, `
		SELECT src_id, dst_id, kind_id, confidence
		FROM edges
		WHERE index_run_id = ?
	`, runID)
	if err != nil {
		return nil, fmt.Errorf("csr: query edges for run %d: %w", runID, err)
	}
	defer rows.Close()

	idToNode := make(map[int64]int32, nodeHint)
	nodeToID := make([]int64, 0, nodeHint)
	outDegree := make([]int32, 0, nodeHint)
	inDegree := make([]int32, 0, nodeHint)
	loaded := make([]loadedEdge, 0, edgeHint)

	nodeOf := func(id int64) (int32, error) {
		if idx, ok := idToNode[id]; ok {
			return idx, nil
		}
		if len(nodeToID) >= maxCSRIndex {
			return 0, fmt.Errorf("csr: %d nodes exceeds the int32 index limit of %d", len(nodeToID)+1, maxCSRIndex)
		}
		idx := int32(len(nodeToID)) //nolint:gosec // bounded by the maxCSRIndex check above
		idToNode[id] = idx
		nodeToID = append(nodeToID, id)
		outDegree = append(outDegree, 0)
		inDegree = append(inDegree, 0)
		return idx, nil
	}

	var kinds []model.EdgeKind
	var confs []model.Confidence
	kindIdx := make(map[int64]uint8)
	confIdx := make(map[string]uint8)
	// A kind id edge_kinds does not hold reads as "", as the view's NULL
	// name did; the foreign key keeps that from happening.
	kindOf := func(id int64) (uint8, error) {
		if i, ok := kindIdx[id]; ok {
			return i, nil
		}
		if len(kinds) >= 256 {
			return 0, fmt.Errorf("csr: more than 256 edge kinds in run %d", runID)
		}
		k := internKind([]byte(kindName[id]))
		i := uint8(len(kinds)) //nolint:gosec // bounded by the 256 check above
		kindIdx[id] = i
		kinds = append(kinds, k)
		return i, nil
	}
	confOf := func(b []byte) (uint8, error) {
		if i, ok := confIdx[string(b)]; ok {
			return i, nil
		}
		if len(confs) >= 256 {
			return 0, fmt.Errorf("csr: more than 256 confidences in run %d", runID)
		}
		c := internConfidence(b)
		i := uint8(len(confs)) //nolint:gosec // bounded by the 256 check above
		confIdx[string(c)] = i
		confs = append(confs, c)
		return i, nil
	}

	for rows.Next() {
		var srcID, dstID, kindID int64
		var conf sql.RawBytes
		if err := rows.Scan(&srcID, &dstID, &kindID, &conf); err != nil {
			return nil, fmt.Errorf("csr: scan edge: %w", err)
		}
		src, err := nodeOf(srcID)
		if err != nil {
			return nil, err
		}
		dst, err := nodeOf(dstID)
		if err != nil {
			return nil, err
		}
		k, err := kindOf(kindID)
		if err != nil {
			return nil, err
		}
		c, err := confOf(conf)
		if err != nil {
			return nil, err
		}
		outDegree[src]++
		inDegree[dst]++
		loaded = append(loaded, loadedEdge{src: src, dst: dst, kind: k, conf: c})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("csr: rows iteration: %w", err)
	}
	_ = rows.Close()

	edgeCount := len(loaded)
	if err := checkCSRBounds(len(nodeToID), edgeCount); err != nil {
		return nil, err
	}

	// Each node's file, read in the same transaction as its edges, so a
	// later patch knows which edges a changed file held.
	nodeFile, err := loadNodeFiles(ctx, tx, runID, idToNode)
	if err != nil {
		return nil, err
	}

	numNodes := len(nodeToID)
	outOffsets := make([]int32, numNodes+1)
	inOffsets := make([]int32, numNodes+1)
	for i := 0; i < numNodes; i++ {
		outOffsets[i+1] = outOffsets[i] + outDegree[i]
		inOffsets[i+1] = inOffsets[i] + inDegree[i]
	}

	// Release degree counts before allocating edge arrays.
	outDegree = nil
	inDegree = nil

	if edgeCount == 0 {
		return &CSRGraph{
			runID:      runID,
			idToNode:   idToNode,
			nodeToID:   nodeToID,
			outOffsets: outOffsets,
			outEdges:   nil,
			inOffsets:  inOffsets,
			inEdges:    nil,
			kinds:      kinds,
			confs:      confs,
			nodeFile:   nodeFile,
		}, nil
	}

	outEdges := make([]CSREdge, edgeCount)
	inEdges := make([]CSREdge, edgeCount)

	outCursor := make([]int32, numNodes)
	copy(outCursor, outOffsets[:numNodes])

	inCursor := make([]int32, numNodes)
	copy(inCursor, inOffsets[:numNodes])

	for _, le := range loaded {
		// The scan's interned indices are the snapshot's own.
		posOut := outCursor[le.src]
		outCursor[le.src]++
		outEdges[posOut] = CSREdge{Target: le.dst, kind: le.kind, conf: le.conf}

		posIn := inCursor[le.dst]
		inCursor[le.dst]++
		inEdges[posIn] = CSREdge{Target: le.src, kind: le.kind, conf: le.conf}
	}
	loaded = nil //nolint:ineffassign,wastedassign // drop the transient records before returning

	return &CSRGraph{
		runID:      runID,
		idToNode:   idToNode,
		nodeToID:   nodeToID,
		outOffsets: outOffsets,
		outEdges:   outEdges,
		inOffsets:  inOffsets,
		inEdges:    inEdges,
		kinds:      kinds,
		confs:      confs,
		nodeFile:   nodeFile,
	}, nil
}

// NodeCount returns the total number of distinct symbols in the CSR graph.
func (c *CSRGraph) NodeCount() int {
	return len(c.nodeToID)
}

// EdgeCount returns the total number of directed edges in the CSR graph.
func (c *CSRGraph) EdgeCount() int {
	return len(c.outEdges)
}

// Degree returns the degree of a symbol in the given direction.
func (c *CSRGraph) Degree(symbolID int64, dir Direction) int {
	idx, ok := c.idToNode[symbolID]
	if !ok {
		return 0
	}
	switch dir {
	case Outgoing:
		return int(c.outOffsets[idx+1] - c.outOffsets[idx])
	case Incoming:
		return int(c.inOffsets[idx+1] - c.inOffsets[idx])
	case Both:
		return int((c.outOffsets[idx+1] - c.outOffsets[idx]) + (c.inOffsets[idx+1] - c.inOffsets[idx]))
	default:
		return 0
	}
}

// Traverse is the cost-ordered in-memory traversal; the same search as
// Graph.Traverse (search.go), with the same validation: an invalid Direction is
// an error, empty Roots is an empty result, and every root is returned at depth
// 0 whether or not the snapshot holds an edge for it.
func (c *CSRGraph) Traverse(ctx context.Context, q Query) (Result, error) {
	if _, err := q.Direction.scans(); err != nil {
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

	allowedKinds := make(map[model.EdgeKind]bool, len(q.Kinds))
	for _, k := range q.Kinds {
		allowedKinds[k] = true
	}

	hubLimit, err := c.hubLimit(q, allowedKinds)
	if err != nil {
		return Result{}, err
	}
	filter := c.filter(allowedKinds, q.MinConfidence)

	hk := searchHooks{
		expand: func(ctx context.Context, from []int64, visit func(hop) error) error {
			for _, id := range from {
				if err := ctx.Err(); err != nil {
					return err
				}
				// A root the snapshot does not hold (an isolated symbol or an
				// unknown id) has no edges to follow.
				n, ok := c.idToNode[id]
				if !ok {
					continue
				}
				if q.Direction == Outgoing || q.Direction == Both {
					if err := c.visitEdges(id, c.outEdges[c.outOffsets[n]:c.outOffsets[n+1]], filter, visit); err != nil {
						return err
					}
				}
				if q.Direction == Incoming || q.Direction == Both {
					if err := c.visitEdges(id, c.inEdges[c.inOffsets[n]:c.inOffsets[n+1]], filter, visit); err != nil {
						return err
					}
				}
			}
			return nil
		},
	}
	if hubLimit > 0 {
		hk.degrees = func(_ context.Context, ids []int64) (map[int64]int, error) {
			deg := make(map[int64]int, len(ids))
			for _, id := range ids {
				if n, ok := c.idToNode[id]; ok {
					deg[id] = c.degreeForQuery(n, q.Direction, filter)
				}
			}
			return deg, nil
		}
	}
	return costSearch(ctx, q, q.Roots, hubLimit, hk)
}

// visitEdges calls visit with one hop per edge in edges that passes the
// query's kind and confidence filters, returning the first error.
func (c *CSRGraph) visitEdges(from int64, edges []CSREdge, f *edgeFilter, visit func(hop) error) error {
	for _, e := range edges {
		if !f.admits(e) {
			continue
		}
		if err := visit(hop{from: from, to: c.nodeToID[e.Target], kind: c.kinds[e.kind], conf: c.confs[e.conf]}); err != nil {
			return err
		}
	}
	return nil
}

func (c *CSRGraph) degreeForQuery(node int32, dir Direction, f *edgeFilter) int {
	deg := 0
	countEdges := func(edges []CSREdge) {
		for _, e := range edges {
			if f.admits(e) {
				deg++
			}
		}
	}

	if dir == Outgoing || dir == Both {
		start := c.outOffsets[node]
		end := c.outOffsets[node+1]
		countEdges(c.outEdges[start:end])
	}
	if dir == Incoming || dir == Both {
		start := c.inOffsets[node]
		end := c.inOffsets[node+1]
		countEdges(c.inEdges[start:end])
	}
	return deg
}

// hubLimit resolves the effective degree limit for q against this snapshot,
// or 0 for no pruning, with the semantics of Graph.hubLimit: a positive
// HubDegreeLimit wins, otherwise a set HubPercentile is validated and resolved
// against the degrees counted under the query's direction, kinds and
// confidence floor, then floored at minHubDegree.
func (c *CSRGraph) hubLimit(q Query, kinds map[model.EdgeKind]bool) (int, error) {
	if q.HubDegreeLimit > 0 {
		return q.HubDegreeLimit, nil
	}
	if err := checkHubPercentile(q.HubPercentile); err != nil {
		return 0, err
	}
	if q.HubPercentile == 0 {
		return 0, nil
	}
	key := csrHubKey{pct: q.HubPercentile, dir: q.Direction, kinds: fmt.Sprint(q.Kinds), conf: q.MinConfidence}
	c.hubMu.Lock()
	defer c.hubMu.Unlock()
	if limit, ok := c.hubLimits[key]; ok {
		return limit, nil
	}
	limit := c.percentileDegree(q.HubPercentile, q.Direction, kinds, q.MinConfidence)
	if limit < minHubDegree {
		limit = minHubDegree
	}
	if c.hubLimits == nil || len(c.hubLimits) >= maxHubLimitCache {
		c.hubLimits = make(map[csrHubKey]int, 4)
	}
	c.hubLimits[key] = limit
	return limit, nil
}

// percentileDegree is percentileQuery over the snapshot: the degree at rank
// percentileRank among nodes with at least one matching edge in dir. Nodes
// with no matching edge do not count, as in the SQL statement. It returns 0
// when no node has a matching edge.
func (c *CSRGraph) percentileDegree(pct float64, dir Direction, kinds map[model.EdgeKind]bool, minConf model.Confidence) int {
	degs := make([]int, 0, len(c.nodeToID))
	f := c.filter(kinds, minConf)
	for n := range c.nodeToID {
		// Safe: len(nodeToID) is bounded by maxCSRIndex when the snapshot is built.
		if d := c.degreeForQuery(int32(n), dir, f); d > 0 { //nolint:gosec // bounded by maxCSRIndex
			degs = append(degs, d)
		}
	}
	if len(degs) == 0 {
		return 0
	}
	sort.Ints(degs)
	return degs[percentileRank(len(degs), pct)-1]
}
