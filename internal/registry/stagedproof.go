package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
)

// ProofBatch is a compiler import's verdicts, computed before anything is
// written.
type ProofBatch struct {
	RuledOut  []int64 // references the compilers resolved to something else
	Installed []int64 // references seen against an installed copy
	Withdraw  []int64 // heuristic edges the compilers proved false
}

// StagedProofResult is what ApplyStagedProof changed.
type StagedProofResult struct {
	Files, RuledOut, Unbound, InstalledCopy, Withdrawn int
}

const proofStageChunk = 2000

// StageProof stores a batch in proof_staging, proofStageChunk rows per short
// write transaction, and returns its id. Nothing a reader sees changes.
func (r *Registry) StageProof(ctx context.Context, b ProofBatch) (int64, error) {
	type row struct {
		kind string
		id   int64
	}
	var all []row
	for _, id := range b.RuledOut {
		all = append(all, row{"ruled_out", id})
	}
	for _, id := range b.Installed {
		all = append(all, row{"installed", id})
	}
	for _, id := range b.Withdraw {
		all = append(all, row{"withdraw_edge", id})
	}
	var batch int64
	first := true
	for first || len(all) > 0 {
		n := min(proofStageChunk, len(all))
		tx, err := r.db.BeginWrite(ctx)
		if err != nil {
			return batch, fmt.Errorf("registry: stage proof: begin: %w", err)
		}
		if first {
			// Taken under the write lock, so two imports never share an id.
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(batch_id), 0) + 1 FROM proof_staging`).Scan(&batch); err != nil {
				_ = tx.Rollback()
				return 0, fmt.Errorf("registry: stage proof: %w", err)
			}
			first = false
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO proof_staging (batch_id, kind, row_id) VALUES (?,?,?)`)
		if err != nil {
			_ = tx.Rollback()
			return batch, fmt.Errorf("registry: stage proof: %w", err)
		}
		for _, x := range all[:n] {
			if _, err := stmt.ExecContext(ctx, batch, x.kind, x.id); err != nil {
				_ = stmt.Close()
				_ = tx.Rollback()
				return batch, fmt.Errorf("registry: stage proof: %w", err)
			}
		}
		_ = stmt.Close()
		if err := tx.Commit(); err != nil {
			return batch, fmt.Errorf("registry: stage proof: commit: %w", err)
		}
		all = all[n:]
	}
	return batch, nil
}

// DiscardStagedProof drops a staged batch that will not be applied.
func (r *Registry) DiscardStagedProof(ctx context.Context, batch int64) error {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM proof_staging WHERE batch_id = ?`, batch); err != nil {
		return err
	}
	return tx.Commit()
}

// ApplyStagedProof replaces the run's compiler proof with the staged batch in
// one write transaction: the earlier proof is cleared, coverage is recorded
// per tool, references are marked, heuristic edges withdrawn (and recorded in
// edge_withdrawals, as DeleteEdges does), and the batch deleted. byTool maps
// each compiler indexer to the paths it covered.
func (r *Registry) ApplyStagedProof(ctx context.Context, runID, batch int64, byTool map[string][]string) (StagedProofResult, error) {
	return r.ApplyStagedProofKeeping(ctx, runID, batch, byTool, nil)
}

// ApplyStagedProofKeeping is ApplyStagedProof that leaves the coverage and the
// ruled-out and installed marks of the files at keep as they are.
func (r *Registry) ApplyStagedProofKeeping(ctx context.Context, runID, batch int64, byTool map[string][]string, keep []string) (StagedProofResult, error) {
	var res StagedProofResult
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return res, fmt.Errorf("registry: apply proof: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := clearCompilerProofTx(ctx, tx, runID, keep); err != nil {
		return res, err
	}
	tools := make([]string, 0, len(byTool))
	for t := range byTool {
		tools = append(tools, t)
	}
	sort.Strings(tools)
	for _, t := range tools {
		n, err := recordCompilerCoverageTx(ctx, tx, runID, t, byTool[t])
		if err != nil {
			return res, err
		}
		res.Files += n
	}

	const stagedIDs = `id IN (SELECT row_id FROM proof_staging WHERE batch_id = ?1 AND kind = ?2)`
	exec := func(q string, args ...any) (int, error) {
		out, err := tx.ExecContext(ctx, q, args...)
		if err != nil {
			return 0, err
		}
		n, _ := out.RowsAffected()
		return int(n), nil
	}
	n, err := exec(`
		UPDATE symbol_references
		   SET prior_resolution   = CASE WHEN prior_resolution = '' THEN resolution ELSE prior_resolution END,
		       resolution         = 'unresolved',
		       resolved_symbol_id = NULL,
		       resolution_source  = ?3
		 WHERE resolution = 'resolved' AND resolution_source <> 'compiler' AND `+stagedIDs,
		batch, "ruled_out", ResolutionSourceRuledOut)
	if err != nil {
		return res, fmt.Errorf("registry: apply proof: unbind ruled-out references: %w", err)
	}
	res.RuledOut, res.Unbound = n, n
	if n, err = exec(`
		UPDATE symbol_references
		   SET prior_resolution   = CASE WHEN prior_resolution = '' THEN resolution ELSE prior_resolution END,
		       resolution         = 'unresolved',
		       resolution_source  = ?3
		 WHERE resolution <> 'resolved' AND resolution_source = '' AND `+stagedIDs,
		batch, "ruled_out", ResolutionSourceRuledOut); err != nil {
		return res, fmt.Errorf("registry: apply proof: mark ruled-out references: %w", err)
	}
	res.RuledOut += n
	if res.InstalledCopy, err = exec(`
		UPDATE symbol_references
		   SET prior_resolution   = CASE WHEN prior_resolution = '' THEN resolution ELSE prior_resolution END,
		       resolution         = 'unresolved',
		       resolution_source  = ?3
		 WHERE resolution <> 'resolved' AND resolution_source = '' AND `+stagedIDs,
		batch, "installed", ResolutionSourceInstalled); err != nil {
		return res, fmt.Errorf("registry: apply proof: mark installed-copy references: %w", err)
	}
	const stagedEdges = `e.id IN (SELECT row_id FROM proof_staging WHERE batch_id = ? AND kind = 'withdraw_edge')`
	if _, err := tx.ExecContext(ctx, recordWithdrawal+stagedEdges,
		withdrawnCompilerProvedFalse, r.now(), batch); err != nil {
		return res, fmt.Errorf("registry: apply proof: record withdrawn edges: %w", err)
	}
	if res.Withdrawn, err = exec(`DELETE FROM edges WHERE id IN (SELECT row_id FROM proof_staging WHERE batch_id = ? AND kind = 'withdraw_edge')`, batch); err != nil {
		return res, fmt.Errorf("registry: apply proof: withdraw edges: %w", err)
	}
	if _, err := exec(`DELETE FROM proof_staging WHERE batch_id = ?`, batch); err != nil {
		return res, fmt.Errorf("registry: apply proof: drop staged batch: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("registry: apply proof: commit: %w", err)
	}
	return res, nil
}

// ReferencesInPaths streams the references of the run's files at paths, in
// the order and shape of CoveredReferences, without needing the coverage to
// be recorded first.
func (r *Registry) ReferencesInPaths(ctx context.Context, runID int64, paths []string, fn func(RefSite) error) error {
	js, err := json.Marshal(paths)
	if err != nil {
		return err
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT sr.id, f.path, sr.start_line, sr.start_col, sr.receiver_kind, sr.name, sr.resolution = 'resolved', sr.resolution_source = 'compiler', sr.kind
		  FROM files f
		  JOIN symbol_references sr ON sr.file_id = f.id
		 WHERE f.index_run_id = ? AND f.path IN (SELECT value FROM json_each(?))
		   AND sr.index_run_id = ? AND sr.start_line > 0
		 ORDER BY f.path, sr.start_line, sr.id`, runID, string(js), runID)
	if err != nil {
		return fmt.Errorf("registry: references in paths: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var s RefSite
		if err := rows.Scan(&s.ID, &s.Path, &s.Line, &s.Col, &s.ReceiverKind, &s.Name, &s.Resolved, &s.ByCompiler, &s.Kind); err != nil {
			return fmt.Errorf("registry: references in paths: scan: %w", err)
		}
		if err := fn(s); err != nil {
			return err
		}
	}
	return rows.Err()
}

// LanguagesOfPaths lists the languages of the run's files at paths, as
// CoveredLanguages does for recorded coverage.
func (r *Registry) LanguagesOfPaths(ctx context.Context, runID int64, paths []string) ([]string, error) {
	js, err := json.Marshal(paths)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT language FROM files
		 WHERE index_run_id = ? AND language <> '' AND path IN (SELECT value FROM json_each(?))
		 ORDER BY language`, runID, string(js))
	if err != nil {
		return nil, fmt.Errorf("registry: languages of paths: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
