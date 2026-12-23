package registry

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/sutrakam/graphlume/pkg/model"
)

// DocNodes returns the run's document nodes, the OpenAPI operations and ADR
// decisions, with signature and doc, ordered by file and line. The kinds are
// written into the statement, not bound, so it plans on the partial index
// idx_symbols_doc_nodes (migration 0049): a run with none answers from an
// empty index range instead of a scan of every symbol.
func (r *Registry) DocNodes(ctx context.Context, runID int64) ([]SymbolHit, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.name, s.fqn, s.kind, f.path, s.start_line, s.end_line,
		       s.confidence, s.source, s.exported, COALESCE(s.signature, ''), COALESCE(s.doc, '')
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind IN ('operation', 'decision')
		 ORDER BY f.path, s.start_line, s.id`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: document nodes: %w", err)
	}
	defer rows.Close()
	var out []SymbolHit
	for rows.Next() {
		var h SymbolHit
		if err := rows.Scan(&h.ID, &h.Name, &h.FQN, &h.Kind, &h.FilePath, &h.StartLine, &h.EndLine,
			&h.Confidence, &h.Source, &h.Exported, &h.Signature, &h.Doc); err != nil {
			return nil, fmt.Errorf("registry: scan document node: %w", err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// DocLink is a stored edge starting at a document node.
type DocLink struct {
	ID, SrcID, DstID int64
	Kind             string
	Confidence       string
	Source           string
	EvidenceFile     string
	EvidenceLine     int
	Detail           string
}

// DocLinks returns the edges that start at the given document nodes.
func (r *Registry) DocLinks(ctx context.Context, runID int64, srcIDs []int64) ([]DocLink, error) {
	if len(srcIDs) == 0 {
		return nil, nil
	}
	ids, err := json.Marshal(srcIDs)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.id, e.src_id, e.dst_id, e.kind, e.confidence, e.source, e.evidence_file, e.evidence_line,
		       COALESCE(e.detail, '')
		  FROM edges_v e
		 WHERE e.src_id IN (SELECT value FROM json_each(?)) AND e.index_run_id = ?`, string(ids), runID)
	if err != nil {
		return nil, fmt.Errorf("registry: document links: %w", err)
	}
	defer rows.Close()
	var out []DocLink
	for rows.Next() {
		var d DocLink
		if err := rows.Scan(&d.ID, &d.SrcID, &d.DstID, &d.Kind, &d.Confidence, &d.Source, &d.EvidenceFile,
			&d.EvidenceLine, &d.Detail); err != nil {
			return nil, fmt.Errorf("registry: scan document link: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeleteDocLinks deletes the edges with the given ids that start at a
// document node, and returns how many went. The link pass calls it with the
// links a document no longer states; any other id is left alone.
func (r *Registry) DeleteDocLinks(ctx context.Context, runID int64, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	js, err := json.Marshal(ids)
	if err != nil {
		return 0, err
	}
	res, err := r.db.ExecWrite(ctx, `
		DELETE FROM edges
		 WHERE index_run_id = ? AND id IN (SELECT value FROM json_each(?))
		   AND src_id IN (SELECT id FROM symbols WHERE index_run_id = ? AND kind IN ('operation', 'decision'))`,
		runID, string(js), runID)
	if err != nil {
		return 0, fmt.Errorf("registry: delete document links: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// FileIDsByPath returns the ids of the run's files at the given paths; a
// path the run does not hold is absent from the map.
func (r *Registry) FileIDsByPath(ctx context.Context, runID int64, paths []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(paths) == 0 {
		return out, nil
	}
	js, err := json.Marshal(paths)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT f.path, f.id FROM files f
		 WHERE f.index_run_id = ? AND f.path IN (SELECT value FROM json_each(?))`, runID, string(js))
	if err != nil {
		return nil, fmt.Errorf("registry: files by path: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		var id int64
		if err := rows.Scan(&p, &id); err != nil {
			return nil, err
		}
		out[p] = id
	}
	return out, rows.Err()
}

// FileNode returns the id of a file's own node (kind file), 0 when it has
// none. It only reads; FileCaller creates one.
func (r *Registry) FileNode(ctx context.Context, runID, fileID int64) (int64, error) {
	var id int64
	err := r.db.QueryRowContext(ctx,
		`SELECT id FROM symbols WHERE file_id = ? AND index_run_id = ? AND kind = 'file' LIMIT 1`,
		fileID, runID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("registry: file node of %d: %w", fileID, err)
	}
	return id, nil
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
