package graph

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// CSREdge is one directed hop in the in-memory graph index.
type CSREdge struct {
	Target     int32
	Kind       model.EdgeKind
	Confidence model.Confidence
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

		posOut := outCursor[src]
		outCursor[src]++
		outEdges[posOut] = CSREdge{
			Target:     dst,
			Kind:       e.Kind,
			Confidence: e.Confidence,
		}

		posIn := inCursor[dst]
		inCursor[dst]++
		inEdges[posIn] = CSREdge{
			Target:     src,
			Kind:       e.Kind,
			Confidence: e.Confidence,
		}
	}

	return &CSRGraph{
		runID:      runID,
		idToNode:   idToNode,
		nodeToID:   nodeToID,
		outOffsets: outOffsets,
		outEdges:   outEdges,
		inOffsets:  inOffsets,
		inEdges:    inEdges,
	}, nil
}

// csrEdgeScans counts the SELECT ... FROM edges queries LoadCSR runs.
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
	tx, err := g.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("csr: begin tx for run %d: %w", runID, err)
	}
	// Read-only transaction: Rollback is the normal release, its error is moot.
	defer func() { _ = tx.Rollback() }()

	csrEdgeScans.Add(1)
	rows, err := tx.QueryContext(ctx, `
		SELECT src_id, dst_id, kind, confidence
		FROM edges
		WHERE index_run_id = ?
	`, runID)
	if err != nil {
		return nil, fmt.Errorf("csr: query edges for run %d: %w", runID, err)
	}
	defer rows.Close()

	idToNode := make(map[int64]int32, 4096)
	nodeToID := make([]int64, 0, 4096)
	outDegree := make([]int32, 0, 4096)
	inDegree := make([]int32, 0, 4096)
	loaded := make([]loadedEdge, 0, 4096)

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
	kindIdx := make(map[string]uint8)
	confIdx := make(map[string]uint8)
	kindOf := func(b []byte) (uint8, error) {
		if i, ok := kindIdx[string(b)]; ok {
			return i, nil
		}
		if len(kinds) >= 256 {
			return 0, fmt.Errorf("csr: more than 256 edge kinds in run %d", runID)
		}
		k := internKind(b)
		i := uint8(len(kinds)) //nolint:gosec // bounded by the 256 check above
		kindIdx[string(k)] = i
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
		var srcID, dstID int64
		var kind, conf sql.RawBytes
		if err := rows.Scan(&srcID, &dstID, &kind, &conf); err != nil {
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
		k, err := kindOf(kind)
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
		}, nil
	}

	outEdges := make([]CSREdge, edgeCount)
	inEdges := make([]CSREdge, edgeCount)

	outCursor := make([]int32, numNodes)
	copy(outCursor, outOffsets[:numNodes])

	inCursor := make([]int32, numNodes)
	copy(inCursor, inOffsets[:numNodes])

	for _, le := range loaded {
		k := kinds[le.kind]
		c := confs[le.conf]

		posOut := outCursor[le.src]
		outCursor[le.src]++
		outEdges[posOut] = CSREdge{
			Target:     le.dst,
			Kind:       k,
			Confidence: c,
		}

		posIn := inCursor[le.dst]
		inCursor[le.dst]++
		inEdges[posIn] = CSREdge{
			Target:     le.src,
			Kind:       k,
			Confidence: c,
		}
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
					if err := c.visitEdges(id, c.outEdges[c.outOffsets[n]:c.outOffsets[n+1]], allowedKinds, q.MinConfidence, visit); err != nil {
						return err
					}
				}
				if q.Direction == Incoming || q.Direction == Both {
					if err := c.visitEdges(id, c.inEdges[c.inOffsets[n]:c.inOffsets[n+1]], allowedKinds, q.MinConfidence, visit); err != nil {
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
					deg[id] = c.degreeForQuery(n, q.Direction, allowedKinds, q.MinConfidence)
				}
			}
			return deg, nil
		}
	}
	return costSearch(ctx, q, q.Roots, hubLimit, hk)
}

// visitEdges calls visit with one hop per edge in edges that passes the
// query's kind and confidence filters, returning the first error.
func (c *CSRGraph) visitEdges(from int64, edges []CSREdge, kinds map[model.EdgeKind]bool, minConf model.Confidence, visit func(hop) error) error {
	for _, e := range edges {
		if len(kinds) > 0 && !kinds[e.Kind] {
			continue
		}
		if minConf != "" && e.Confidence.Rank() < minConf.Rank() {
			continue
		}
		if err := visit(hop{from: from, to: c.nodeToID[e.Target], kind: e.Kind, conf: e.Confidence}); err != nil {
			return err
		}
	}
	return nil
}

func (c *CSRGraph) degreeForQuery(node int32, dir Direction, kinds map[model.EdgeKind]bool, minConf model.Confidence) int {
	deg := 0
	countEdges := func(edges []CSREdge) {
		for _, e := range edges {
			if len(kinds) > 0 && !kinds[e.Kind] {
				continue
			}
			if minConf != "" && e.Confidence.Rank() < minConf.Rank() {
				continue
			}
			deg++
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
	for n := range c.nodeToID {
		// Safe: len(nodeToID) is bounded by maxCSRIndex when the snapshot is built.
		if d := c.degreeForQuery(int32(n), dir, kinds, minConf); d > 0 { //nolint:gosec // bounded by maxCSRIndex
			degs = append(degs, d)
		}
	}
	if len(degs) == 0 {
		return 0
	}
	sort.Ints(degs)
	return degs[percentileRank(len(degs), pct)-1]
}
