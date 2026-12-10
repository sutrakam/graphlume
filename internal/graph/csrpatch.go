package graph

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/snapshot"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// csrSource builds the generations of a Graph's CSR snapshot: a first load
// reads the run whole, and each later one patches the one before with the
// files the run's change log names (registry.ChangedFilesSince).
type csrSource struct{ g *Graph }

var _ snapshot.Source[*CSRGraph] = csrSource{}

func (s csrSource) Load(ctx context.Context, run, _ int64) (*CSRGraph, error) {
	return s.g.LoadCSR(ctx, run)
}

func (s csrSource) Changed(ctx context.Context, run, since int64) ([]int64, bool, error) {
	files, ok, err := s.g.reg.ChangedFilesSince(ctx, run, since)
	if err != nil {
		return nil, false, fmt.Errorf("csr: %w", err)
	}
	return files, ok, nil
}

func (s csrSource) Patch(ctx context.Context, base *CSRGraph, run int64, files []int64) (*CSRGraph, error) {
	if s.g.csrBuildHook != nil {
		s.g.csrBuildHook()
	}
	if base.nodeFile == nil || base.runID != run {
		return s.g.LoadCSR(ctx, run)
	}
	return s.g.patchCSR(ctx, base, files)
}

// loadNodeFiles reads the file of every node's symbol, indexed like nodeToID.
func loadNodeFiles(ctx context.Context, tx store.Reader, runID int64, idToNode map[int64]int32) ([]int64, error) {
	nodeFile := make([]int64, len(idToNode))
	rows, err := tx.QueryContext(ctx, `SELECT id, file_id FROM symbols WHERE index_run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("csr: query symbol files of run %d: %w", runID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, file int64
		if err := rows.Scan(&id, &file); err != nil {
			return nil, fmt.Errorf("csr: scan symbol file: %w", err)
		}
		if n, ok := idToNode[id]; ok {
			nodeFile[n] = file
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("csr: symbol files: %w", err)
	}
	return nodeFile, nil
}

// patchCSR builds the snapshot that follows base after the rows of files
// changed. base is not modified; what the two share (the id map when the
// node set is unchanged) is never written again.
//
// Every edge written, deleted or re-pointed since base was built had an end
// in one of files, as it stood then or as it stands now, and every symbol
// deleted or moved was in one of them (the graph_change_log triggers). So
// base's edges with no end in those files (by the files base recorded) are
// unchanged, and the edges with an end in them now are read again: together
// they are what a full reload reads, without its pass over every edge. The
// work in memory is in node indices: base's numbering is kept, a node left
// with no edge gives its slot to one from the end, and only the nodes that
// moved or came and went touch the id map.
func (g *Graph) patchCSR(ctx context.Context, base *CSRGraph, files []int64) (*CSRGraph, error) {
	changed := make(map[int64]bool, len(files))
	for _, f := range files {
		changed[f] = true
	}
	var fresh []freshEdge
	if len(files) > 0 {
		var err error
		if fresh, err = g.readFileEdges(ctx, base.runID, files); err != nil {
			return nil, err
		}
	}

	var tab edgeTables
	for _, k := range base.kinds {
		if _, err := tab.kindOf(k); err != nil {
			return nil, err
		}
	}
	for _, c := range base.confs {
		if _, err := tab.confOf(c); err != nil {
			return nil, err
		}
	}

	// Base's edges with no end in a changed file, in node indices.
	n0 := len(base.nodeToID)
	edges := make([]loadedEdge, 0, len(base.outEdges)+len(fresh))
	for n := 0; n < n0; n++ {
		if changed[base.nodeFile[n]] {
			continue
		}
		for _, e := range base.outEdges[base.outOffsets[n]:base.outOffsets[n+1]] {
			if !changed[base.nodeFile[e.Target]] {
				edges = append(edges, loadedEdge{src: int32(n), dst: e.Target, kind: e.kind, conf: e.conf}) //nolint:gosec // n < n0, a node count that fits in int32
			}
		}
	}

	// The re-read edges. Their ends keep base's index or take a new one
	// after it; fileNow records the file each stands in now.
	var addedIDs []int64
	added := map[int64]int32{}
	fileNow := map[int32]int64{}
	nodeOf := func(id, file int64) (int32, error) {
		n, ok := base.idToNode[id]
		if !ok {
			if n, ok = added[id]; !ok {
				if n0+len(addedIDs) >= maxCSRIndex {
					return 0, fmt.Errorf("csr: %d nodes exceeds the int32 index limit of %d", n0+len(addedIDs)+1, maxCSRIndex)
				}
				n = int32(n0 + len(addedIDs)) //nolint:gosec // bounded by the maxCSRIndex check above
				added[id] = n
				addedIDs = append(addedIDs, id)
			}
		}
		fileNow[n] = file
		return n, nil
	}
	for _, fe := range fresh {
		src, err := nodeOf(fe.src, fe.srcFile)
		if err != nil {
			return nil, err
		}
		dst, err := nodeOf(fe.dst, fe.dstFile)
		if err != nil {
			return nil, err
		}
		k, err := tab.kindOf(fe.kind)
		if err != nil {
			return nil, err
		}
		c, err := tab.confOf(fe.conf)
		if err != nil {
			return nil, err
		}
		edges = append(edges, loadedEdge{src: src, dst: dst, kind: k, conf: c})
	}
	if err := checkCSRBounds(n0+len(addedIDs), len(edges)); err != nil {
		return nil, err
	}

	// A node is kept while an edge has it at an end.
	total := n0 + len(addedIDs)
	used := make([]bool, total)
	for _, e := range edges {
		used[e.src], used[e.dst] = true, true
	}
	idOf := func(n int) int64 {
		if n < n0 {
			return base.nodeToID[n]
		}
		return addedIDs[n-n0]
	}
	fileOf := func(n int) int64 {
		if f, ok := fileNow[int32(n)]; ok { //nolint:gosec // n < total, which fits in int32
			return f
		}
		return base.nodeFile[n]
	}

	// Compact: each unused slot below the final count takes a used node from
	// above it, so only those nodes are renumbered.
	count := 0
	for _, u := range used {
		if u {
			count++
		}
	}
	remap := make(map[int32]int32)
	hi := total - 1
	for lo := 0; lo < count; lo++ {
		if used[lo] {
			continue
		}
		for !used[hi] {
			hi--
		}
		remap[int32(hi)] = int32(lo) //nolint:gosec // both below total, which fits in int32
		hi--
	}

	nodeToID := make([]int64, count)
	nodeFile := make([]int64, count)
	for n := 0; n < total; n++ {
		if !used[n] {
			continue
		}
		to := n
		if r, ok := remap[int32(n)]; ok { //nolint:gosec // n < total, which fits in int32
			to = int(r)
		}
		nodeToID[to] = idOf(n)
		nodeFile[to] = fileOf(n)
	}

	// The id map is base's when no node came, went or moved; otherwise a
	// copy with those changes.
	idToNode := base.idToNode
	if count != n0 || len(addedIDs) > 0 || len(remap) > 0 {
		idToNode = maps.Clone(base.idToNode)
		for n := 0; n < n0; n++ {
			if !used[n] {
				delete(idToNode, base.nodeToID[n])
			}
		}
		for n := n0; n < total; n++ {
			if used[n] {
				idToNode[addedIDs[n-n0]] = int32(n) //nolint:gosec // n < total, which fits in int32
			}
		}
		for from, to := range remap {
			idToNode[idOf(int(from))] = to
		}
	}
	if len(remap) > 0 {
		for i := range edges {
			if r, ok := remap[edges[i].src]; ok {
				edges[i].src = r
			}
			if r, ok := remap[edges[i].dst]; ok {
				edges[i].dst = r
			}
		}
	}

	outOffsets := make([]int32, count+1)
	inOffsets := make([]int32, count+1)
	for _, e := range edges {
		outOffsets[e.src+1]++
		inOffsets[e.dst+1]++
	}
	for i := 0; i < count; i++ {
		outOffsets[i+1] += outOffsets[i]
		inOffsets[i+1] += inOffsets[i]
	}
	var outEdges, inEdges []CSREdge
	if len(edges) > 0 {
		outEdges = make([]CSREdge, len(edges))
		inEdges = make([]CSREdge, len(edges))
		outCursor := slices.Clone(outOffsets[:count])
		inCursor := slices.Clone(inOffsets[:count])
		for _, e := range edges {
			outEdges[outCursor[e.src]] = CSREdge{Target: e.dst, kind: e.kind, conf: e.conf}
			outCursor[e.src]++
			inEdges[inCursor[e.dst]] = CSREdge{Target: e.src, kind: e.kind, conf: e.conf}
			inCursor[e.dst]++
		}
	}
	return &CSRGraph{
		runID:      base.runID,
		idToNode:   idToNode,
		nodeToID:   nodeToID,
		outOffsets: outOffsets,
		outEdges:   outEdges,
		inOffsets:  inOffsets,
		inEdges:    inEdges,
		kinds:      tab.kinds,
		confs:      tab.confs,
		nodeFile:   nodeFile,
	}, nil
}

// freshEdge is an edge read again for a patch, with its ends' files.
type freshEdge struct {
	src, dst         int64
	kind             model.EdgeKind
	conf             model.Confidence
	srcFile, dstFile int64
}

// readFileEdges reads every edge of run with an end in one of files.
func (g *Graph) readFileEdges(ctx context.Context, runID int64, files []int64) ([]freshEdge, error) {
	// Numbered placeholders: the run is ?1 and the files follow it, whatever
	// order the statement names them in.
	var ph strings.Builder
	args := make([]any, 0, len(files)+1)
	args = append(args, runID)
	for i, f := range files {
		if i > 0 {
			ph.WriteString(",")
		}
		fmt.Fprintf(&ph, "?%d", i+2)
		args = append(args, f)
	}
	// Two arms rather than one OR, so each is served by the index on its
	// end (idx_edges_src, idx_edges_dst); the second leaves out what the
	// first read. The unary + keeps the planner off edges_identity, whose
	// leading run id would have it read every edge of the run. A file
	// belongs to one run, so the symbols need no run filter.
	q := `
		WITH cs(id) AS (SELECT id FROM symbols WHERE file_id IN (` + ph.String() + `))
		SELECT e.src_id, e.dst_id, e.kind, e.confidence, ss.file_id, ds.file_id
		  FROM edges_v e JOIN symbols ss ON ss.id = e.src_id JOIN symbols ds ON ds.id = e.dst_id
		 WHERE +e.index_run_id = ?1 AND e.src_id IN (SELECT id FROM cs)
		UNION ALL
		SELECT e.src_id, e.dst_id, e.kind, e.confidence, ss.file_id, ds.file_id
		  FROM edges_v e JOIN symbols ss ON ss.id = e.src_id JOIN symbols ds ON ds.id = e.dst_id
		 WHERE +e.index_run_id = ?1 AND e.dst_id IN (SELECT id FROM cs) AND e.src_id NOT IN (SELECT id FROM cs)`
	rows, err := g.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("csr: read changed files' edges of run %d: %w", runID, err)
	}
	defer rows.Close()
	var out []freshEdge
	for rows.Next() {
		var src, dst, srcFile, dstFile int64
		var kind, conf sql.RawBytes
		if err := rows.Scan(&src, &dst, &kind, &conf, &srcFile, &dstFile); err != nil {
			return nil, fmt.Errorf("csr: scan changed edge: %w", err)
		}
		out = append(out, freshEdge{src: src, dst: dst, kind: internKind(kind), conf: internConfidence(conf), srcFile: srcFile, dstFile: dstFile})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("csr: changed edges: %w", err)
	}
	return out, nil
}
