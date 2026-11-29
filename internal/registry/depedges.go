package registry

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// DependencyEdge is one edge between two definitions with what a
// whole-graph rule reads of its ends: their names, files and lines.
type DependencyEdge struct {
	SrcID, DstID int64
	Kind         model.EdgeKind
	Confidence   model.Confidence
	// EvidenceFile and EvidenceLine are where the edge is written; empty and
	// 0 when it carries no evidence.
	EvidenceFile string
	EvidenceLine int
	SrcName      string
	// SrcTopLevel marks an edge from a file's own top-level code (the
	// synthetic file caller, see FileCallerKind); SrcName is then that
	// caller's name and SrcLine 0.
	SrcTopLevel bool
	SrcPath     string
	SrcLine     int
	DstName     string
	DstPath     string
}

// DependencyEdges returns the run's edges of the given kinds, each joined to
// both ends, in one query; an edge from a file's top-level code is marked
// SrcTopLevel. Reading every file, every symbol and
// every edge into memory to join them there cost a policy check seconds on a
// large index, most of it decoding symbol columns no rule reads.
func (r *Registry) DependencyEdges(ctx context.Context, runID int64, kinds []string) ([]DependencyEdge, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(kinds)+1)
	args = append(args, runID)
	for _, k := range kinds {
		args = append(args, k)
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.src_id, e.dst_id, e.kind, e.confidence, e.evidence_file, e.evidence_line,
		       ss.name, ss.kind = 'file', sf.path, ss.start_line, ds.name, df.path
		  FROM edges e
		  JOIN symbols ss ON ss.id = e.src_id
		  JOIN files sf   ON sf.id = ss.file_id
		  JOIN symbols ds ON ds.id = e.dst_id
		  JOIN files df   ON df.id = ds.file_id
		 WHERE e.index_run_id = ? AND e.kind IN (`+strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",")+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: dependency edges: %w", err)
	}
	defer rows.Close()
	var out []DependencyEdge
	for rows.Next() {
		var d DependencyEdge
		var kind, conf string
		if err := rows.Scan(&d.SrcID, &d.DstID, &kind, &conf, &d.EvidenceFile, &d.EvidenceLine,
			&d.SrcName, &d.SrcTopLevel, &d.SrcPath, &d.SrcLine, &d.DstName, &d.DstPath); err != nil {
			return nil, fmt.Errorf("registry: dependency edges: scan: %w", err)
		}
		d.Kind, d.Confidence = model.EdgeKind(kind), model.Confidence(conf)
		out = append(out, d)
	}
	return out, rows.Err()
}

// DependencyEdgeRef is a dependency edge as a whole-graph rule reads it for
// every edge: integers for its ends and their files, the source's start line,
// and where the edge is written. Names are read only for the edges a rule
// reports (SymbolNames), paths once per run (FilePaths): decoding two names
// and two paths for each of hundreds of thousands of edges was most of a
// policy check's cost.
type DependencyEdgeRef struct {
	SrcID, DstID         int64
	Kind                 model.EdgeKind
	Confidence           model.Confidence
	EvidenceFile         string
	EvidenceLine         int
	SrcTopLevel          bool
	SrcFileID, DstFileID int64
	SrcLine              int
}

// DependencyEdgeRefs returns the run's edges of the given kinds with their
// ends' files, in one query joined only to symbols. Kind, confidence and
// evidence file repeat across edges, so each distinct value is kept once.
func (r *Registry) DependencyEdgeRefs(ctx context.Context, runID int64, kinds []string) ([]DependencyEdgeRef, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(kinds)+1)
	args = append(args, runID)
	for _, k := range kinds {
		args = append(args, k)
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.src_id, e.dst_id, e.kind, e.confidence, e.evidence_file, e.evidence_line,
		       ss.kind = 'file', ss.file_id, ss.start_line, ds.file_id
		  FROM edges e
		  JOIN symbols ss ON ss.id = e.src_id
		  JOIN symbols ds ON ds.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.kind IN (`+strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",")+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: dependency edge refs: %w", err)
	}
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
			return nil, fmt.Errorf("registry: dependency edge refs: scan: %w", err)
		}
		d.Kind, d.Confidence, d.EvidenceFile = model.EdgeKind(intern(kind)), model.Confidence(intern(conf)), intern(evidence)
		out = append(out, d)
	}
	return out, rows.Err()
}

// SymbolNames returns the names of the given symbols, read in batches; a
// repeated id is read once.
func (r *Registry) SymbolNames(ctx context.Context, ids []int64) (map[int64]string, error) {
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
		rows, err := r.db.QueryContext(ctx, `SELECT id, name FROM symbols WHERE id IN (`+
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
