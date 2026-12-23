package registry

import (
	"context"
	"fmt"
)

// ChangeLogKeep is how many mutation sequences of graph_change_log a run
// keeps (migration 0041). A snapshot built longer ago than that is loaded
// whole rather than patched.
const ChangeLogKeep = 64

// MaxPatchFiles is the most changed files a snapshot is patched with; past
// it, reading the run whole costs about as much and is simpler.
const MaxPatchFiles = 500

// ChangedFilesSince returns the files whose graph rows changed in runID since
// mutation sequence since: those of every graph_change_log row at that
// sequence or later. ok is false when that is not known: the records were
// pruned, a writer marked the run changed everywhere, or more than
// MaxPatchFiles files changed.
func (r *Registry) ChangedFilesSince(ctx context.Context, runID, since int64) (files []int64, ok bool, err error) {
	tx, end, err := r.db.ReadTx(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("registry: changed files: begin: %w", err)
	}
	defer end()

	// Both reads in one transaction: a prune between them cannot hide rows.
	var seq int64
	if err := tx.QueryRowContext(ctx, `SELECT mutation_seq FROM index_runs WHERE id = ?`, runID).Scan(&seq); err != nil {
		return nil, false, fmt.Errorf("registry: changed files: run %d: %w", runID, err)
	}
	if since > seq || since < seq-ChangeLogKeep {
		return nil, false, nil
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT file_id FROM graph_change_log
		 WHERE index_run_id = ? AND seq >= ? ORDER BY file_id`, runID, since)
	if err != nil {
		return nil, false, fmt.Errorf("registry: changed files: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, false, fmt.Errorf("registry: changed files: scan: %w", err)
		}
		if id == 0 || len(files) >= MaxPatchFiles {
			return nil, false, nil
		}
		files = append(files, id)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("registry: changed files: %w", err)
	}
	return files, true, nil
}

// ChangedVectorFilesSince returns the files whose vectors were written in
// runID after its vector write count stood at since (Fingerprint.
// VectorWrites): those graph_vector_change (migration 0044) holds at a
// later count. ok is false when that is not known: since is past the
// count, or more than MaxPatchFiles files changed. Vectors deleted with
// their symbols, and deleted files, are named by ChangedFilesSince.
func (r *Registry) ChangedVectorFilesSince(ctx context.Context, runID, since int64) (files []int64, ok bool, err error) {
	tx, end, err := r.db.ReadTx(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("registry: changed vector files: begin: %w", err)
	}
	defer end()

	var count int64
	if err := tx.QueryRowContext(ctx, `
		SELECT COALESCE((SELECT vector_writes FROM graph_change_count WHERE index_run_id = ?), 0)`, runID).Scan(&count); err != nil {
		return nil, false, fmt.Errorf("registry: changed vector files: run %d: %w", runID, err)
	}
	if since > count {
		return nil, false, nil
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT file_id FROM graph_vector_change
		 WHERE index_run_id = ? AND writes > ? ORDER BY file_id LIMIT ?`, runID, since, MaxPatchFiles+1)
	if err != nil {
		return nil, false, fmt.Errorf("registry: changed vector files: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, false, fmt.Errorf("registry: changed vector files: scan: %w", err)
		}
		if len(files) >= MaxPatchFiles {
			return nil, false, nil
		}
		files = append(files, id)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("registry: changed vector files: %w", err)
	}
	return files, true, nil
}
