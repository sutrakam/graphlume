package registry

import (
	"context"
	"fmt"
)

// HeuristicEdge is one call edge as the resolver claimed it: the tier and
// source before any compiler upgrade, and the rule (edges.detail) that chose
// it. It is the unit scripts/bench/calibrate adjudicates.
type HeuristicEdge struct {
	File       string // evidence file, repository-relative
	Line       int
	Language   string
	Kind       string // CALLS or INSTANTIATES
	Reason     string // edges.detail; "" when the resolver recorded none
	Confidence string // the resolver's tier
	DstName    string
	DstFQN     string
	DstFile    string
}

// HeuristicCallEdges returns every CALLS and INSTANTIATES edge the resolver
// produced in a run, including one a compiler later upgraded in place (its
// prior_* columns keep the resolver's claim).
func (r *Registry) HeuristicCallEdges(ctx context.Context, runID int64) ([]HeuristicEdge, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.evidence_file, e.evidence_line, COALESCE(f.language, ''), e.kind,
		       COALESCE(e.detail, ''),
		       CASE WHEN e.prior_source = 'source_code' THEN e.prior_confidence ELSE e.confidence END,
		       d.name, COALESCE(d.fqn, ''), COALESCE(df.path, '')
		  FROM edges_v e
		  JOIN symbols d ON d.id = e.dst_id
		  LEFT JOIN files df ON df.id = d.file_id
		  LEFT JOIN files f ON f.index_run_id = e.index_run_id AND f.path = e.evidence_file
		 WHERE e.index_run_id = ?
		   AND e.kind IN ('CALLS', 'INSTANTIATES')
		   AND (e.source = 'source_code' OR e.prior_source = 'source_code')
		 ORDER BY e.evidence_file, e.evidence_line, d.fqn`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: heuristic call edges for run %d: %w", runID, err)
	}
	defer func() { _ = rows.Close() }()
	var out []HeuristicEdge
	for rows.Next() {
		var h HeuristicEdge
		if err := rows.Scan(&h.File, &h.Line, &h.Language, &h.Kind, &h.Reason, &h.Confidence,
			&h.DstName, &h.DstFQN, &h.DstFile); err != nil {
			return nil, fmt.Errorf("registry: heuristic call edges for run %d: %w", runID, err)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("registry: heuristic call edges for run %d: %w", runID, err)
	}
	return out, nil
}
