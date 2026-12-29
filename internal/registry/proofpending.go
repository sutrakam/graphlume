package registry

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// LowerEdited lowers to high every exact edge of the run whose evidence file
// or target's file is one of paths, unless its detail is skipDetail: the
// compiler-proven edges an incremental pass changed the code under and that
// no compiler in that pass checked again. Each keeps source compiler and
// says why in its detail (EditedDetail, naming the evidence file when it
// changed and the target's file otherwise), so the next compiler pass that
// proves it raises it back to exact (UpgradeEdges) and one that no longer
// proves it retracts it (RetractStale).
//
// WHY. A proof is about the code the compiler read. An edit after it may keep
// the call, retarget it or remove it, and until a compiler reads the new code
// nothing knows which; exact says a compiler proved it, which no compiler has
// for the code as it is now. skipDetail names the producer that did check the
// pass's changes (the built-in Go type check, when it ran over them): its
// edges are settled by that check, not here.
//
// Returns how many edges were lowered.
func (r *Registry) LowerEdited(ctx context.Context, runID int64, paths []string, skipDetail string) (int, error) {
	return r.lowerProof(ctx, runID, paths, skipDetail, nil)
}

// LowerRestored lowers, as LowerEdited does, the compiler edges into or out of
// paths that were not exact before a cached index was read again. keep is what
// ExactAt returned for the same paths then: proof another index gave, which the
// cached one says nothing about.
func (r *Registry) LowerRestored(ctx context.Context, runID int64, paths []string, keep map[int64]bool) (int, error) {
	return r.lowerProof(ctx, runID, paths, "", keep)
}

// editedProofSQL selects as hit the exact compiler edges into or out of the
// files whose paths ?2 lists.
const editedProofSQL = `
		WITH edited(id, path) AS (
		       SELECT f.id, f.path FROM files f
		        WHERE f.index_run_id = ?1 AND f.path IN (SELECT value FROM json_each(?2))),
		     hit(id) AS (
		       SELECT e.id FROM edited x CROSS JOIN edges e INDEXED BY idx_edges_compiler
		        WHERE e.index_run_id = ?1 AND e.evidence_file_id = x.id
		          AND e.source_id = 1 AND e.confidence = 'exact'
		       UNION
		       SELECT e.id FROM edited x CROSS JOIN symbols d CROSS JOIN edges e INDEXED BY idx_edges_dst
		        WHERE d.file_id = x.id AND e.dst_id = d.id AND e.index_run_id = ?1
		          AND e.source_id = 1 AND e.confidence = 'exact')`

// ExactAt returns the ids of the exact compiler edges into or out of paths.
func (r *Registry) ExactAt(ctx context.Context, runID int64, paths []string) (map[int64]bool, error) {
	out := map[int64]bool{}
	if len(paths) == 0 {
		return out, nil
	}
	pj, err := json.Marshal(paths)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, editedProofSQL+` SELECT id FROM hit`, runID, string(pj))
	if err != nil {
		return nil, fmt.Errorf("registry: exact edges of files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (r *Registry) lowerProof(ctx context.Context, runID int64, paths []string, skipDetail string, keep map[int64]bool) (int, error) {
	if len(paths) == 0 {
		return 0, nil
	}
	pj, err := json.Marshal(paths)
	if err != nil {
		return 0, err
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: lower edited proof: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, editedProofSQL+`
		SELECT e.id, COALESCE(e.detail, ''), COALESCE(ef.path, e.evidence_path, ''), COALESCE(df.path, '')
		  FROM hit h
		  JOIN edges e ON e.id = h.id
		  LEFT JOIN files ef ON ef.id = e.evidence_file_id
		  LEFT JOIN symbols ds ON ds.id = e.dst_id
		  LEFT JOIN files df ON df.id = ds.file_id
		 WHERE COALESCE(e.detail, '') <> ?3`, runID, string(pj), skipDetail)
	if err != nil {
		return 0, fmt.Errorf("registry: lower edited proof: %w", err)
	}
	changed := make(map[string]bool, len(paths))
	for _, p := range paths {
		changed[p] = true
	}
	type lowered struct {
		id     int64
		detail string
	}
	var todo []lowered
	for rows.Next() {
		var (
			id                   int64
			detail, evid, dstDir string
		)
		if err := rows.Scan(&id, &detail, &evid, &dstDir); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("registry: lower edited proof: scan: %w", err)
		}
		if keep[id] {
			continue
		}
		what := dstDir
		if changed[evid] {
			what = evid
		}
		todo = append(todo, lowered{id: id, detail: EditedDetail(detail, what)})
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	_ = rows.Close()
	if len(todo) == 0 {
		return 0, nil
	}
	upd, err := tx.PrepareContext(ctx, `UPDATE edges SET confidence = 'high', detail = ? WHERE id = ? AND confidence = 'exact'`)
	if err != nil {
		return 0, fmt.Errorf("registry: lower edited proof: prepare: %w", err)
	}
	defer func() { _ = upd.Close() }()
	for _, l := range todo {
		if _, err := upd.ExecContext(ctx, l.detail, l.id); err != nil {
			return 0, fmt.Errorf("registry: lower edge %d: %w", l.id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("registry: lower edited proof: commit: %w", err)
	}
	return len(todo), nil
}

// LowerMarked lowers to high every exact compiler edge of the run whose detail
// says its proof predates the code (StaleDetail): such an edge is never
// exact. A writer that lands an edge with that note through UpgradeEdges
// (which writes the tier it is given and only raises) calls it after.
func (r *Registry) LowerMarked(ctx context.Context, runID int64) (int, error) {
	res, err := r.db.ExecWrite(ctx, `
		UPDATE edges SET confidence = 'high'
		 WHERE index_run_id = ? AND source_id = 1 AND confidence = 'exact'
		   AND instr(COALESCE(detail, ''), ?) > 0`, runID, staleMark)
	if err != nil {
		return 0, fmt.Errorf("registry: lower noted proof: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// ProofPending is how many compiler edges of the run were lowered because
// their proof predates the code they join: the edges awaiting re-proof.
func (r *Registry) ProofPending(ctx context.Context, runID int64) (int64, error) {
	var n int64
	if err := r.db.QueryRowContext(ctx, `
		SELECT count(*) FROM edges INDEXED BY idx_edges_compiler
		 WHERE index_run_id = ? AND source_id = 1 AND instr(COALESCE(detail, ''), ?) > 0`,
		runID, staleMark).Scan(&n); err != nil {
		return 0, fmt.Errorf("registry: count edges awaiting re-proof: %w", err)
	}
	return n, nil
}

// ProofPendingOf is how many edges into or out of symbol await re-proof, and
// the reason one of them gives ("compiler proof predates the edit to ...").
func (r *Registry) ProofPendingOf(ctx context.Context, runID, symbolID int64) (int64, string, error) {
	var (
		n      int64
		detail sql.NullString
	)
	err := r.db.QueryRowContext(ctx, `
		SELECT count(*), min(detail) FROM (
		  SELECT e.detail FROM edges e INDEXED BY idx_edges_src
		   WHERE e.src_id = ?2 AND e.index_run_id = ?1 AND e.source_id = 1
		     AND instr(COALESCE(e.detail, ''), ?3) > 0
		  UNION ALL
		  SELECT e.detail FROM edges e INDEXED BY idx_edges_dst
		   WHERE e.dst_id = ?2 AND e.index_run_id = ?1 AND e.source_id = 1
		     AND instr(COALESCE(e.detail, ''), ?3) > 0)`,
		runID, symbolID, staleMark).Scan(&n, &detail)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, "", fmt.Errorf("registry: edges of symbol %d awaiting re-proof: %w", symbolID, err)
	}
	reason, _ := StaleReason(detail.String)
	return n, reason, nil
}
