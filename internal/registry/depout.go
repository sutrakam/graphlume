package registry

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// dep_file_out (migration 0006) keeps, for each file of the run with a path,
// every dependency edge from its definitions as DependencyEdgeRefs, packed
// in one value. A rule that reports from a part of the graph (forbid_edge's
// globs, the hops of a reported cycle) reads the files it needs in one row
// each: reading the same edges from `edges` costs a row lookup per edge, and
// a broad glob matches tens of thousands of them.
//
// The packed form. Integers are varints: up to the definition count, and a
// definition's top-level flag, unsigned; the rest zigzag.
//
//	version (1), edge count
//	string count, then each evidence file: length, bytes
//	definition count, then per definition (ascending id):
//	  id - previous id, top level (0/1), start line, edge count, then per edge:
//	    target id - definition id, target file id, kind<<2 | confidence,
//	    evidence file (string index), evidence line
//
// kind indexes policy.DependencyKinds and confidence depConfidences: the
// edges' columns allow nothing else for these kinds, and a change to either
// list needs a migration that marks every run for a full sum.

const depOutVersion = 1

// depConfidences are the confidences an edge may carry (edges.confidence's
// CHECK), in the order the packed form numbers them.
var depConfidences = []model.Confidence{model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow}

// encodeDepOut packs one file's dependency edges. The order of edges does
// not matter to any reader (every rule orders what it reports by value), so
// they are sorted to make the packing deterministic.
func encodeDepOut(refs []DependencyEdgeRef) ([]byte, error) {
	kindIdx := map[model.EdgeKind]int{}
	for i, k := range policy.DependencyKinds {
		kindIdx[model.EdgeKind(k)] = i
	}
	confIdx := map[model.Confidence]int{}
	for i, c := range depConfidences {
		confIdx[c] = i
	}
	sorted := append([]DependencyEdgeRef(nil), refs...)
	sort.Slice(sorted, func(a, b int) bool {
		x, y := &sorted[a], &sorted[b]
		switch {
		case x.SrcID != y.SrcID:
			return x.SrcID < y.SrcID
		case x.DstID != y.DstID:
			return x.DstID < y.DstID
		case x.Kind != y.Kind:
			return x.Kind < y.Kind
		case x.EvidenceFile != y.EvidenceFile:
			return x.EvidenceFile < y.EvidenceFile
		}
		return x.EvidenceLine < y.EvidenceLine
	})

	strIdx := map[string]int{}
	var strs []string
	for _, e := range sorted {
		if _, ok := strIdx[e.EvidenceFile]; !ok {
			strIdx[e.EvidenceFile] = len(strs)
			strs = append(strs, e.EvidenceFile)
		}
	}
	b := make([]byte, 0, 16+len(sorted)*10)
	b = binary.AppendUvarint(b, depOutVersion)
	b = binary.AppendUvarint(b, uint64(len(sorted)))
	b = binary.AppendUvarint(b, uint64(len(strs)))
	for _, s := range strs {
		b = binary.AppendUvarint(b, uint64(len(s)))
		b = append(b, s...)
	}
	var syms []int // start of each definition's edges in sorted
	for i := range sorted {
		if i == 0 || sorted[i].SrcID != sorted[i-1].SrcID {
			syms = append(syms, i)
		}
	}
	b = binary.AppendUvarint(b, uint64(len(syms)))
	var prev int64
	for si, start := range syms {
		end := len(sorted)
		if si+1 < len(syms) {
			end = syms[si+1]
		}
		d := sorted[start]
		top := uint64(0)
		if d.SrcTopLevel {
			top = 1
		}
		b = binary.AppendVarint(b, d.SrcID-prev)
		prev = d.SrcID
		b = binary.AppendUvarint(b, top)
		b = binary.AppendVarint(b, int64(d.SrcLine))
		b = binary.AppendVarint(b, int64(end-start))
		for _, e := range sorted[start:end] {
			if e.SrcTopLevel != d.SrcTopLevel || e.SrcLine != d.SrcLine {
				return nil, fmt.Errorf("definition %d read with two start lines", e.SrcID)
			}
			k, ok := kindIdx[e.Kind]
			if !ok {
				return nil, fmt.Errorf("edge kind %q is not a dependency kind", e.Kind)
			}
			c, ok := confIdx[e.Confidence]
			if !ok {
				return nil, fmt.Errorf("edge confidence %q is not a known tier", e.Confidence)
			}
			b = binary.AppendVarint(b, e.DstID-e.SrcID)
			b = binary.AppendVarint(b, e.DstFileID)
			b = binary.AppendVarint(b, int64(k<<2|c))
			b = binary.AppendVarint(b, int64(strIdx[e.EvidenceFile]))
			b = binary.AppendVarint(b, int64(e.EvidenceLine))
		}
	}
	return b, nil
}

var errDepOutCorrupt = errors.New("dependency edges of a file are corrupt")

// decodeDepOut is the edges packed in b, all from file fileID.
func decodeDepOut(fileID int64, b []byte) ([]DependencyEdgeRef, error) {
	uv := func() uint64 {
		v, n := binary.Uvarint(b)
		if n <= 0 {
			b = nil
			return 0
		}
		b = b[n:]
		return v
	}
	sv := func() int64 {
		v, n := binary.Varint(b)
		if n <= 0 {
			b = nil
			return 0
		}
		b = b[n:]
		return v
	}
	if len(b) == 0 || uv() != depOutVersion {
		return nil, errDepOutCorrupt
	}
	total := uv()
	if total > uint64(len(b)) { // every edge takes several bytes
		return nil, errDepOutCorrupt
	}
	out := make([]DependencyEdgeRef, 0, total)
	nStr := uv()
	if nStr > uint64(len(b)) {
		return nil, errDepOutCorrupt
	}
	strs := make([]string, nStr)
	for i := range strs {
		l := uv()
		if l > uint64(len(b)) {
			return nil, errDepOutCorrupt
		}
		strs[i] = string(b[:l])
		b = b[l:]
	}
	nSym := uv()
	if b == nil || nSym > uint64(len(b)) { // every definition takes several bytes
		return nil, errDepOutCorrupt
	}
	var src int64
	for ; nSym > 0; nSym-- {
		if b == nil { // ran out of bytes before the last definition
			return nil, errDepOutCorrupt
		}
		src += sv()
		top := uv() == 1
		line := int(sv())
		for nEdge := sv(); nEdge > 0; nEdge-- {
			dst := src + sv()
			dstFile := sv()
			kc := sv()
			ev := sv()
			evLine := int(sv())
			k, c := kc>>2, kc&3
			if b == nil || kc < 0 || k >= int64(len(policy.DependencyKinds)) || ev < 0 || ev >= int64(len(strs)) {
				return nil, errDepOutCorrupt
			}
			out = append(out, DependencyEdgeRef{SrcID: src, DstID: dst,
				Kind: model.EdgeKind(policy.DependencyKinds[k]), Confidence: depConfidences[c],
				EvidenceFile: strs[ev], EvidenceLine: evLine,
				SrcTopLevel: top, SrcFileID: fileID, DstFileID: dstFile, SrcLine: line})
		}
	}
	if b == nil || len(b) != 0 || uint64(len(out)) != total {
		return nil, errDepOutCorrupt
	}
	return out, nil
}

// depEdgesFrom reads the dependency edges from the definitions of the given
// files. The join order is fixed: the files' definitions, then their edges
// by idx_edges_src. Left to choose, SQLite reads every edge of the run
// through idx_edges_conf to save a lookup.
func depEdgesFrom(ctx context.Context, q rowsQuerier, runID int64, files []int64) ([]DependencyEdgeRef, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT e.src_id, e.dst_id, e.kind, e.confidence, e.evidence_file, e.evidence_line,
		       ss.kind = 'file', ss.file_id, ss.start_line, ds.file_id
		  FROM json_each(?2) t
		  CROSS JOIN symbols ss ON ss.file_id = t.value
		  CROSS JOIN edges e ON e.index_run_id = ?1 AND e.src_id = ss.id
		  CROSS JOIN symbols ds ON ds.id = e.dst_id
		 WHERE e.kind IN (`+depKindsSQL+`)`, runID, jsonIDs(files))
	if err != nil {
		return nil, fmt.Errorf("registry: dependency summaries: read edges: %w", err)
	}
	out, err := scanEdgeRefs(rows, nil)
	if err != nil {
		return nil, fmt.Errorf("registry: dependency summaries: read edges: %w", err)
	}
	return out, nil
}

// writeDepOut stores the packed edges of every file of files that has one;
// keep says which source files have a row (files of the run with a path).
// The caller has removed the files' old rows.
func writeDepOut(ctx context.Context, tx execer, runID int64, refs []DependencyEdgeRef, keep func(int64) bool) error {
	byFile := map[int64][]DependencyEdgeRef{}
	for _, e := range refs {
		if keep(e.SrcFileID) {
			byFile[e.SrcFileID] = append(byFile[e.SrcFileID], e)
		}
	}
	ids := make([]int64, 0, len(byFile))
	for id := range byFile {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
	for _, id := range ids {
		packed, err := encodeDepOut(byFile[id])
		if err != nil {
			return fmt.Errorf("registry: dependency summaries: pack the edges of file %d: %w", id, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO dep_file_out (file_id, index_run_id, edges) VALUES (?, ?, ?)`, id, runID, packed); err != nil {
			return fmt.Errorf("registry: dependency summaries: store the edges of file %d: %w", id, err)
		}
	}
	return nil
}

// OutEdges is every dependency edge from the definitions of the given files,
// as DependencyEdgeRefs returns them, read from dep_file_out, by source
// file. A file whose definitions have no dependency is not in the map.
func (s *DependencySummaries) OutEdges(ctx context.Context, files []int64) (map[int64][]DependencyEdgeRef, error) {
	if len(files) == 0 {
		return nil, nil
	}
	rows, err := s.tx.QueryContext(ctx, `
		SELECT o.file_id, o.edges
		  FROM json_each(?2) t CROSS JOIN dep_file_out o ON o.file_id = t.value
		 WHERE o.index_run_id = ?1`, s.runID, jsonIDs(files))
	if err != nil {
		return nil, fmt.Errorf("registry: dependency edges of files: %w", err)
	}
	defer rows.Close()
	out := make(map[int64][]DependencyEdgeRef, len(files))
	for rows.Next() {
		var id int64
		var packed sql.RawBytes // decoded before the next row; strings are copied
		if err := rows.Scan(&id, &packed); err != nil {
			return nil, fmt.Errorf("registry: dependency edges of files: scan: %w", err)
		}
		if out[id], err = decodeDepOut(id, packed); err != nil {
			return nil, fmt.Errorf("registry: dependency edges of file %d: %w", id, err)
		}
	}
	return out, rows.Err()
}
