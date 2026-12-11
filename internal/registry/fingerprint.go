package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Fingerprint identifies the content of a run cheaply enough to check on every
// query.
//
// It exists so callers can cache expensive derived structures — the context
// engine's in-memory catalogue is the motivating case, at 55 ms per build on a
// 10,000-symbol run and over a second at 94,000 — without risking a stale
// answer.
//
// KEYING ON runID ALONE WOULD BE WRONG. A committed run is not immutable:
// incremental indexing updates it IN PLACE (see registry/inplace.go), so the
// same run id can describe different content minute to minute while a developer
// edits. A cache keyed only on the id would serve pre-edit results indefinitely,
// which is the exact staleness this product exists to eliminate.
type Fingerprint struct {
	RunID       int64
	Files       int64
	Symbols     int64
	MaxSymbolID int64
	MaxFileID   int64
	MutationSeq int64
	// Writes counts the writes to the run's symbols, files and vectors that
	// the change log saw (migration 0044), one per row. It moves with every
	// such write even when the writer forgot MarkMutated and the counts above
	// stayed the same (a rename in place), so a cache keyed on the
	// fingerprint never answers from what the run held before.
	Writes int64
}

// CatalogueFingerprint reads a run's fingerprint.
//
// Two indexed aggregate scans — one per table — plus a monotonic sequence and
// write-count lookup, paid on every request in exchange for skipping the
// rebuild.
func (r *Registry) CatalogueFingerprint(ctx context.Context, runID int64) (Fingerprint, error) {
	fp := Fingerprint{RunID: runID}
	err := r.db.QueryRowContext(ctx, `
		SELECT f.n, s.n, s.m, f.m, COALESCE(r.mutation_seq, 0),
		       COALESCE((SELECT writes FROM graph_change_count WHERE index_run_id = ?), 0)
		  FROM (SELECT count(*) AS n, COALESCE(max(id),0) AS m
		          FROM files   WHERE index_run_id = ?) AS f,
		       (SELECT count(*) AS n, COALESCE(max(id),0) AS m
		          FROM symbols WHERE index_run_id = ?) AS s,
		       (SELECT mutation_seq
		          FROM index_runs WHERE id = ?) AS r`,
		runID, runID, runID, runID,
	).Scan(&fp.Files, &fp.Symbols, &fp.MaxSymbolID, &fp.MaxFileID, &fp.MutationSeq, &fp.Writes)
	if err != nil {
		return fp, fmt.Errorf("registry: catalogue fingerprint for run %d: %w", runID, err)
	}
	return fp, nil
}

// IndexPosition returns the committed run and its mutation sequence: the pair
// that moves whenever what the index says moves, by a new run or by an
// in-place edit of the committed one. One indexed row read, cheap enough to
// take on every tool call. ErrNoCommittedRun when there is no committed run.
func (r *Registry) IndexPosition(ctx context.Context) (runID, mutationSeq int64, err error) {
	err = r.db.QueryRowContext(ctx,
		`SELECT id, COALESCE(mutation_seq, 0) FROM index_runs WHERE committed = 1`).Scan(&runID, &mutationSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, ErrNoCommittedRun
	}
	if err != nil {
		return 0, 0, fmt.Errorf("registry: index position: %w", err)
	}
	return runID, mutationSeq, nil
}
