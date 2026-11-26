package registry

import (
	"context"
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
