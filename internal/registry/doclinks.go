package registry

import (
	"context"
	"fmt"

	"github.com/sutrakam/graphlume/pkg/model"
)

// SymbolsOfKind returns every symbol of one kind in the run, with its
// signature and doc, ordered by file and line. It is meant for the kinds a
// run holds few of (OpenAPI operations, ADR decisions), not for functions.
func (r *Registry) SymbolsOfKind(ctx context.Context, runID int64, kind string) ([]SymbolHit, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.name, s.fqn, s.kind, f.path, s.start_line, s.end_line,
		       s.confidence, s.source, s.exported, COALESCE(s.signature, ''), COALESCE(s.doc, '')
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind = ?
		 ORDER BY f.path, s.start_line, s.id`, runID, kind)
	if err != nil {
		return nil, fmt.Errorf("registry: symbols of kind %s: %w", kind, err)
	}
	defer rows.Close()
	var out []SymbolHit
	for rows.Next() {
		var h SymbolHit
		if err := rows.Scan(&h.ID, &h.Name, &h.FQN, &h.Kind, &h.FilePath, &h.StartLine, &h.EndLine,
			&h.Confidence, &h.Source, &h.Exported, &h.Signature, &h.Doc); err != nil {
			return nil, fmt.Errorf("registry: scan symbol of kind %s: %w", kind, err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// ClearDocLinks deletes every edge that starts at an OpenAPI operation or an
// ADR decision, so the pass that links them to code
// (pipeline.LinkSpecsAndDecisions) writes the whole set again rather than
// keeping a link whose route or mention has gone. It returns how many went.
func (r *Registry) ClearDocLinks(ctx context.Context, runID int64) (int, error) {
	res, err := r.db.ExecWrite(ctx, `
		DELETE FROM edges
		 WHERE index_run_id = ?
		   AND src_id IN (SELECT id FROM symbols WHERE index_run_id = ? AND kind IN (?, ?))`,
		runID, runID, string(model.KindOperation), string(model.KindDecision))
	if err != nil {
		return 0, fmt.Errorf("registry: clear doc links: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// DocSource is a document that names a symbol: the source of a DOCUMENTS
// edge into it, with what a reader needs to judge it.
type DocSource struct {
	// SymbolHit is the source node: an OpenAPI operation (Kind operation,
	// Signature its operationId), an ADR (Kind decision, Name its title,
	// Signature its status, Doc its date), or a heading or file of another
	// document.
	SymbolHit
	// EdgeConfidence and EdgeSource are the edge's, not the source node's.
	EdgeConfidence string
	EdgeSource     string
	EvidenceFile   string
	EvidenceLine   int
	Detail         string
}

// DocSources returns the documents that name a symbol, strongest first:
// the sources of DOCUMENTS edges into it at or above floor ("" for none),
// at most limit of them.
func (r *Registry) DocSources(ctx context.Context, runID, symbolID int64, floor model.Confidence, limit int) ([]DocSource, error) {
	if limit <= 0 {
		limit = 5
	}
	q := `
		SELECT s.id, s.name, s.fqn, s.kind, f.path, s.start_line, s.end_line,
		       s.confidence, s.source, s.exported, COALESCE(s.signature, ''), COALESCE(s.doc, ''),
		       e.confidence, e.source, e.evidence_file, e.evidence_line, COALESCE(e.detail, '')
		  FROM edges_v e
		  JOIN symbols s ON s.id = e.src_id
		  JOIN files f ON f.id = s.file_id
		 WHERE e.index_run_id = ? AND e.dst_id = ? AND e.kind = ?`
	args := []any{runID, symbolID, string(model.EdgeDocuments)}
	if rank := floor.Rank(); rank > 0 {
		q += ` AND ` + fmt.Sprintf(confidenceRankCase, "e.confidence") + ` >= ?`
		args = append(args, rank)
	}
	q += ` ORDER BY ` + fmt.Sprintf(confidenceRankCase, "e.confidence") + ` DESC, f.path, s.start_line, s.id LIMIT ?`
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: doc sources of %d: %w", symbolID, err)
	}
	defer rows.Close()
	var out []DocSource
	seen := map[int64]bool{}
	for rows.Next() {
		var d DocSource
		if err := rows.Scan(&d.ID, &d.Name, &d.FQN, &d.Kind, &d.FilePath, &d.StartLine, &d.EndLine,
			&d.Confidence, &d.Source, &d.Exported, &d.Signature, &d.Doc,
			&d.EdgeConfidence, &d.EdgeSource, &d.EvidenceFile, &d.EvidenceLine, &d.Detail); err != nil {
			return nil, fmt.Errorf("registry: scan doc source: %w", err)
		}
		// One document naming a symbol on three lines is one source.
		if seen[d.ID] {
			continue
		}
		seen[d.ID] = true
		out = append(out, d)
	}
	return out, rows.Err()
}
