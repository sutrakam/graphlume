package registry

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// DependencyEdgeRef is a dependency edge as a whole-graph rule reads it for
// every edge: integers for its ends and their files, the source's start line,
// and where the edge is written. Names are read only for the edges a rule
// reports (SymbolNames), paths once per run (FilePaths): decoding two names
// and two paths for each of hundreds of thousands of edges was most of a
// policy check's cost.
type DependencyEdgeRef struct {
	// SrcID and DstID are the symbol ids of the edge's two ends.
	SrcID, DstID int64
	Kind         model.EdgeKind
	Confidence   model.Confidence
	// EvidenceFile and EvidenceLine are where the edge is written; empty and
	// 0 when it carries no evidence.
	EvidenceFile string
	EvidenceLine int
	// SrcTopLevel marks an edge from a file's own top-level code (the
	// synthetic file caller, see FileCallerKind).
	SrcTopLevel bool
	// SrcFileID and DstFileID are the ids of the files the two ends are
	// defined in (see FilePaths).
	SrcFileID, DstFileID int64
	// SrcLine is the line the source's definition starts on.
	SrcLine int
}

// DependencyEdgeRefs returns the run's edges of the given kinds with their
// ends' files, in one query joined only to symbols. Kind, confidence and
// evidence file repeat across edges, so each distinct value is kept once.
func (r *Registry) DependencyEdgeRefs(ctx context.Context, runID int64, kinds []string) ([]DependencyEdgeRef, error) {
	return dependencyEdgeRefs(ctx, r.db, runID, kinds)
}

// dependencyEdgeRefs is DependencyEdgeRefs through q, a connection or a
// transaction.
func dependencyEdgeRefs(ctx context.Context, q rowsQuerier, runID int64, kinds []string) ([]DependencyEdgeRef, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(kinds)+1)
	args = append(args, runID)
	for _, k := range kinds {
		args = append(args, k)
	}
	query := `
		SELECT e.src_id, e.dst_id, e.kind, e.confidence, e.evidence_file, e.evidence_line,
		       ss.kind = 'file', ss.file_id, ss.start_line, ds.file_id
		  FROM edges_v e
		  JOIN symbols ss ON ss.id = e.src_id
		  JOIN symbols ds ON ds.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.kind IN (` + strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",") + `)`
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: dependency edge refs: %w", err)
	}
	out, err := scanEdgeRefs(rows, nil)
	if err != nil {
		return nil, fmt.Errorf("registry: dependency edge refs: %w", err)
	}
	return out, nil
}

// scanEdgeRefs reads rows of (src_id, dst_id, kind, confidence,
// evidence_file, evidence_line, source is top level, source file_id, source
// start_line, target file_id) and closes them. keep, when set, sees every
// edge and may fill it in; an edge it refuses is left out.
func scanEdgeRefs(rows *sql.Rows, keep func(*DependencyEdgeRef) bool) ([]DependencyEdgeRef, error) {
	defer rows.Close()
	interned := map[string]string{}
	intern := func(b []byte) string {
		if s, ok := interned[string(b)]; ok {
			return s
		}
		s := string(b)
		interned[s] = s
		return s
	}
	var out []DependencyEdgeRef
	var kind, conf, evidence sql.RawBytes
	for rows.Next() {
		var d DependencyEdgeRef
		if err := rows.Scan(&d.SrcID, &d.DstID, &kind, &conf, &evidence, &d.EvidenceLine,
			&d.SrcTopLevel, &d.SrcFileID, &d.SrcLine, &d.DstFileID); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		d.Kind, d.Confidence, d.EvidenceFile = model.EdgeKind(intern(kind)), model.Confidence(intern(conf)), intern(evidence)
		if keep != nil && !keep(&d) {
			continue
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// SymbolNames returns the names of the given symbols, read in batches; a
// repeated id is read once.
func (r *Registry) SymbolNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	return symbolNames(ctx, r.db, ids)
}

// symbolNames is SymbolNames through q, a connection or a transaction.
func symbolNames(ctx context.Context, q rowsQuerier, ids []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(ids))
	seen := make(map[int64]bool, len(ids))
	uniq := make([]int64, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	const batch = 500
	for start := 0; start < len(uniq); start += batch {
		part := uniq[start:min(start+batch, len(uniq))]
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = id
		}
		rows, err := q.QueryContext(ctx, `SELECT id, name FROM symbols WHERE id IN (`+
			strings.TrimSuffix(strings.Repeat("?,", len(part)), ",")+`)`, args...)
		if err != nil {
			return nil, fmt.Errorf("registry: symbol names: %w", err)
		}
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("registry: symbol names: scan: %w", err)
			}
			out[id] = name
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("registry: symbol names: %w", err)
		}
		if err := rows.Close(); err != nil {
			return nil, fmt.Errorf("registry: symbol names: %w", err)
		}
	}
	return out, nil
}
