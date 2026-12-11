package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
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
	// Writes counts the writes to the run's symbols and files that the
	// change log saw (migration 0044), one per row. It moves with every such
	// write even when the writer forgot MarkMutated and the counts above
	// stayed the same (a rename in place), so a cache keyed on the
	// fingerprint never answers from what the run held before.
	Writes int64
	// VectorWrites counts the writes to the run's vectors (symbol_embeddings),
	// apart from Writes: the background embedder writes thousands at a time
	// without moving MutationSeq, and only the semantic matrix reads them, so
	// a view that never reads vectors keys on the fields above and leaves
	// this one out (WithoutVectors).
	VectorWrites int64
}

// WithoutVectors is fp with VectorWrites cleared: the key of a view that
// reads no vectors.
func (fp Fingerprint) WithoutVectors() Fingerprint {
	fp.VectorWrites = 0
	return fp
}

// fingerprintCache holds the last fingerprint read of each committed run,
// with the write position it was read at.
type fingerprintCache struct {
	mu sync.Mutex
	m  map[int64]cachedFingerprint
}

// fpPosition is where a committed run's writes stand: every write the
// fingerprint's aggregates can see moves one of these (the 0044 triggers
// count each symbols and files row written, a bulk load counts itself), and
// none of them moves back in what is committed.
type fpPosition struct {
	mutationSeq, writes, vectorWrites int64
}

type cachedFingerprint struct {
	pos fpPosition
	fp  Fingerprint
}

// maxCachedFingerprints bounds the cache: the committed run and the one
// before it are all a server asks about.
const maxCachedFingerprints = 4

func (c *fingerprintCache) get(runID int64, pos fpPosition) (Fingerprint, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[runID]
	return e.fp, ok && e.pos == pos
}

func (c *fingerprintCache) put(runID int64, pos fpPosition, fp Fingerprint) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || len(c.m) >= maxCachedFingerprints {
		c.m = make(map[int64]cachedFingerprint, maxCachedFingerprints)
	}
	c.m[runID] = cachedFingerprint{pos: pos, fp: fp}
}

// CatalogueFingerprint reads a run's fingerprint.
//
// The run's write position (mutation_seq and the write counts) is one keyed
// row read. The aggregates (two indexed scans, one per table, linear in the
// run's size) are read only when that position moved since they were last
// read for a committed run: a context request asks for the fingerprint from
// several places (the capability stamp, the catalogue, the semantic matrix,
// the pack cache) and pays for the scans once. An uncommitted run, or a read
// inside a write pass (which sees writes that may yet be rolled back), is
// read whole every time.
func (r *Registry) CatalogueFingerprint(ctx context.Context, runID int64) (Fingerprint, error) {
	var (
		pos       fpPosition
		committed bool
	)
	err := r.db.QueryRowContext(ctx, `
		SELECT r.committed = 1, COALESCE(r.mutation_seq, 0), COALESCE(c.writes, 0), COALESCE(c.vector_writes, 0)
		  FROM index_runs r LEFT JOIN graph_change_count c ON c.index_run_id = r.id
		 WHERE r.id = ?`, runID).Scan(&committed, &pos.mutationSeq, &pos.writes, &pos.vectorWrites)
	if err != nil {
		return Fingerprint{RunID: runID}, fmt.Errorf("registry: catalogue fingerprint for run %d: %w", runID, err)
	}
	cacheable := committed && !store.InPass(ctx)
	if cacheable {
		if fp, ok := r.fps.get(runID, pos); ok {
			return fp, nil
		}
	}
	fp, err := r.readFingerprint(ctx, runID)
	if err != nil {
		return fp, err
	}
	if cacheable && fp.MutationSeq == pos.mutationSeq && fp.Writes == pos.writes && fp.VectorWrites == pos.vectorWrites {
		// Only when no write landed between the two reads: then the
		// aggregates are those of that position.
		r.fps.put(runID, pos, fp)
	}
	return fp, nil
}

// readFingerprint reads a run's fingerprint whole.
func (r *Registry) readFingerprint(ctx context.Context, runID int64) (Fingerprint, error) {
	fp := Fingerprint{RunID: runID}
	err := r.db.QueryRowContext(ctx, `
		SELECT f.n, s.n, s.m, f.m, COALESCE(r.mutation_seq, 0),
		       COALESCE((SELECT writes FROM graph_change_count WHERE index_run_id = ?), 0),
		       COALESCE((SELECT vector_writes FROM graph_change_count WHERE index_run_id = ?), 0)
		  FROM (SELECT count(*) AS n, COALESCE(max(id),0) AS m
		          FROM files   WHERE index_run_id = ?) AS f,
		       (SELECT count(*) AS n, COALESCE(max(id),0) AS m
		          FROM symbols WHERE index_run_id = ?) AS s,
		       (SELECT mutation_seq
		          FROM index_runs WHERE id = ?) AS r`,
		runID, runID, runID, runID, runID,
	).Scan(&fp.Files, &fp.Symbols, &fp.MaxSymbolID, &fp.MaxFileID, &fp.MutationSeq, &fp.Writes, &fp.VectorWrites)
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
