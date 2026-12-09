package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Binding statistics stored with the run (migration 0001).
//
// LanguageBindings and ResolutionStats summarise every reference and every edge
// of a run. They answer the same thing for every question asked of one index
// revision, and recomputing them per process made each relationship answer on a
// 1.9-million-reference index cost seconds that had nothing to do with the
// question. They are computed once, when the index is written, and read back.

// RefreshRunStats recomputes the run's binding statistics and stores them.
//
// Called when a writer has finished with the run: `resolve`, `scip import` and
// the incremental update. It is safe to call at any time and costs the same as
// one live read of the figures, which is the cost it exists to move from every
// question to one write.
//
// Nothing here is a correctness mechanism: a reader trusts the stored rows only
// while run_stats.valid is set, and every write to files, symbols, references
// or edges clears it (the triggers in the migration). Forgetting to call this
// after a new kind of write makes answers slower, never wrong.
//
// What valid = 1 must mean is that no commit landed between the read of the
// figures and the write that vouches for them. The figures are scans of the
// whole run (about half a second on this repository's own index, linear in
// references) and this runs after every edit batch, so holding the write lock
// across them stalled every other writer for that long. With a separate writer
// pool they are therefore computed first, outside the lock, and the write
// transaction checks that nothing was committed to the file since the scans
// began (refreshRunStatsOptimistic). When something was, the figures may
// describe a mix of two states and are thrown away: one more try, then the
// figures are computed with the lock held, as before, so a busy writer cannot
// starve the refresh.
func (r *Registry) RefreshRunStats(ctx context.Context, runID int64) error {
	// A run that has per-file shares recounts only the files written since
	// (runstats_files.go); the scans below are for the first computation and
	// for a write that touched most of the run.
	if done, err := r.refreshRunStatsDelta(ctx, runID); err != nil || done {
		return err
	}
	if r.db.SeparateWriter() {
		for range runStatsOptimisticAttempts {
			done, err := r.refreshRunStatsOptimistic(ctx, runID)
			if err != nil || done {
				return err
			}
		}
	}
	return r.refreshRunStatsLocked(ctx, runID)
}

// runStatsOptimisticAttempts bounds the unlocked computations RefreshRunStats
// tries before it takes the write lock for the computation.
const runStatsOptimisticAttempts = 2

// runStatsComputedHook, when set (tests only), runs after an unlocked
// computation of the figures and before the write transaction begins: the
// window in which a concurrent commit must be noticed.
var runStatsComputedHook func()

// refreshRunStatsOptimistic computes the figures on the reader pool without the
// write lock, then stores them only if no commit reached the database file in
// between. It reports false, with nothing written, when one did.
//
// The witness is PRAGMA data_version on a reader connection held for the
// whole attempt: SQLite changes it whenever another connection commits to the
// file (and on a checkpoint that resets the WAL, which costs only a needless
// retry). It is read before the scans start, so every scan sees at least that
// state, and again once BEGIN IMMEDIATE holds the write lock, so no commit
// can land after the second read. Equal values mean the scans and the write
// see one and the same committed state, which is what the locked path
// guarantees by holding the lock throughout.
//
// The run_stats.valid flag itself cannot be the witness: the triggers only
// clear it when it is set, and a run being refreshed is usually already
// invalid, so a write during the scans would leave no trace there. Nor can
// index_runs.mutation_seq: MarkMutated moves it once at the end of a pass,
// not on each of the pass's commits.
func (r *Registry) refreshRunStatsOptimistic(ctx context.Context, runID int64) (bool, error) {
	watch, err := r.db.Conn(ctx)
	if err != nil {
		return false, fmt.Errorf("registry: run stats: %w", err)
	}
	defer func() { _ = watch.Close() }()
	dataVersion := func() (int64, error) {
		var v int64
		if err := watch.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&v); err != nil {
			return 0, fmt.Errorf("registry: run stats: data version: %w", err)
		}
		return v, nil
	}
	before, err := dataVersion()
	if err != nil {
		return false, err
	}
	figs, err := r.computeBindingFiguresOn(ctx, r.db, true, runID, true)
	if err != nil {
		return false, err
	}
	if runStatsComputedHook != nil {
		runStatsComputedHook()
	}

	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return false, fmt.Errorf("registry: run stats: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	after, err := dataVersion()
	if err != nil {
		return false, err
	}
	if after != before {
		return false, nil
	}
	if err := writeRunStats(ctx, tx, runID, figs); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("registry: run stats: %w", err)
	}
	return true, nil
}

// refreshRunStatsLocked takes the write lock first, then computes the figures:
// no other writer can commit between the read and the valid = 1 written
// below, which is what makes valid = 1 true. With a separate writer pool the
// five scans still run in parallel on reader connections, which see exactly
// the committed state this transaction writes against; without one
// (in-memory, single-connection) they run on the transaction itself.
func (r *Registry) refreshRunStatsLocked(ctx context.Context, runID int64) error {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: run stats: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var q queryer = tx
	parallel := false
	if r.db.SeparateWriter() {
		q, parallel = r.db, true
	}
	figs, err := r.computeBindingFiguresOn(ctx, q, parallel, runID, true)
	if err != nil {
		return err
	}
	if err := writeRunStats(ctx, tx, runID, figs); err != nil {
		return err
	}
	return tx.Commit()
}

// writeRunStats replaces the run's stored figures inside tx.
func writeRunStats(ctx context.Context, tx *sql.Tx, runID int64, figs bindingFigures) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM run_language_stats WHERE index_run_id = ?`, runID); err != nil {
		return fmt.Errorf("registry: run stats: %w", err)
	}
	// One prepared statement for every language: modernc prepares the
	// statement again on each ExecContext otherwise.
	ins, err := tx.PrepareContext(ctx, `
		INSERT INTO run_language_stats (index_run_id, language, files, definitions, relationships,
		       hierarchy, total, resolved, ambiguous, unresolved, ignored, pending)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return fmt.Errorf("registry: run stats: %w", err)
	}
	defer func() { _ = ins.Close() }()
	for lang, l := range figs.langs {
		if _, err := ins.ExecContext(ctx,
			runID, lang, l.Files, l.Definitions, l.Relationships, l.Hierarchy,
			l.Total, l.Resolved, l.Ambiguous, l.Unresolved, l.Ignored, l.Pending); err != nil {
			return fmt.Errorf("registry: run stats: %w", err)
		}
	}
	// The per-file shares the language rows are the sum of, and an empty dirty
	// list: this computation saw every file as it is.
	if err := writeFileStats(ctx, tx, runID, figs.files); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM run_stats_dirty WHERE index_run_id = ?`, runID); err != nil {
		return fmt.Errorf("registry: run stats: %w", err)
	}
	// Written last, in the same transaction, so a reader never sees valid = 1
	// beside rows from an earlier computation.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO run_stats (index_run_id, valid, by_compiler, computed_unix, unreferenced, per_file) VALUES (?, 1, ?, ?, ?, 1)
		ON CONFLICT(index_run_id) DO UPDATE SET valid = 1, by_compiler = excluded.by_compiler,
		       computed_unix = excluded.computed_unix, unreferenced = excluded.unreferenced, per_file = 1`,
		runID, figs.byCompiler, time.Now().Unix(), figs.unreferenced); err != nil {
		return fmt.Errorf("registry: run stats: %w", err)
	}
	return nil
}

// storedRunStats reports whether the run has valid stored statistics. A missing
// table (a database older than this migration, opened by a build that does not
// migrate) is "not stored", not an error.
func (r *Registry) storedRunStats(ctx context.Context, runID int64) (byCompiler int64, ok bool, err error) {
	var valid int
	err = r.db.QueryRowContext(ctx,
		`SELECT valid, by_compiler FROM run_stats WHERE index_run_id = ?`, runID).Scan(&valid, &byCompiler)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, false, nil
	case err != nil && strings.Contains(err.Error(), "no such table"):
		return 0, false, nil
	case err != nil:
		return 0, false, fmt.Errorf("registry: stored run stats: %w", err)
	}
	return byCompiler, valid == 1, nil
}

// storedLanguageBindings returns the stored per-language figures, or false when
// there are none that still describe the run.
func (r *Registry) storedLanguageBindings(ctx context.Context, runID int64) (map[string]LanguageBinding, bool, error) {
	if _, ok, err := r.storedRunStats(ctx, runID); err != nil || !ok {
		return nil, false, err
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT language, files, definitions, relationships, hierarchy,
		       total, resolved, ambiguous, unresolved, ignored, pending
		  FROM run_language_stats WHERE index_run_id = ? ORDER BY language`, runID)
	if err != nil {
		return nil, false, fmt.Errorf("registry: stored language bindings: %w", err)
	}
	defer rows.Close()
	out := map[string]LanguageBinding{}
	for rows.Next() {
		var l LanguageBinding
		if err := rows.Scan(&l.Language, &l.Files, &l.Definitions, &l.Relationships, &l.Hierarchy,
			&l.Total, &l.Resolved, &l.Ambiguous, &l.Unresolved, &l.Ignored, &l.Pending); err != nil {
			return nil, false, fmt.Errorf("registry: stored language bindings: %w", err)
		}
		out[l.Language] = l
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	// A computed run with no languages (an empty index) stores no rows and is
	// still valid; the live read returns the same empty map.
	return out, true, nil
}

// storedResolutionStats returns the run-wide totals from the stored figures.
func (r *Registry) storedResolutionStats(ctx context.Context, runID int64) (ResolutionStats, bool, error) {
	byCompiler, ok, err := r.storedRunStats(ctx, runID)
	if err != nil || !ok {
		return ResolutionStats{}, false, err
	}
	var s ResolutionStats
	if err := r.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(total),0), COALESCE(SUM(resolved),0), COALESCE(SUM(ambiguous),0),
		       COALESCE(SUM(unresolved),0), COALESCE(SUM(ignored),0), COALESCE(SUM(pending),0)
		  FROM run_language_stats WHERE index_run_id = ?`, runID).
		Scan(&s.Total, &s.Resolved, &s.Ambiguous, &s.Unresolved, &s.Ignored, &s.Pending); err != nil {
		return ResolutionStats{}, false, fmt.Errorf("registry: stored resolution stats: %w", err)
	}
	s.ByCompiler = byCompiler
	return s, true, nil
}

func (r *Registry) countUnreferencedOn(ctx context.Context, q queryer, runID int64) (int64, error) {
	args := make([]any, 0, len(unreferencedKinds)+1)
	args = append(args, runID)
	for _, k := range unreferencedKinds {
		args = append(args, k)
	}
	var n int64
	if err := q.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM symbols s NOT INDEXED
		 WHERE s.index_run_id = ?
		   AND s.kind IN (`+placeholders(len(unreferencedKinds))+`)
		   AND NOT EXISTS (SELECT 1 FROM edges e INDEXED BY idx_edges_dst
		                    WHERE `+incomingEdge+`)`, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("registry: count unreferenced symbols: %w", err)
	}
	return n, nil
}

// StoredUnreferencedCount is how many definitions a full scan for unreferenced
// ones would examine, when the run's stored figures are valid. False means
// "not stored": an index written by an older build, or changed since.
func (r *Registry) StoredUnreferencedCount(ctx context.Context, runID int64) (int, bool, error) {
	var valid int
	var n int64
	err := r.db.QueryRowContext(ctx,
		`SELECT valid, unreferenced FROM run_stats WHERE index_run_id = ?`, runID).Scan(&valid, &n)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, false, nil
	case err != nil && (strings.Contains(err.Error(), "no such table") || strings.Contains(err.Error(), "no such column")):
		return 0, false, nil
	case err != nil:
		return 0, false, fmt.Errorf("registry: stored unreferenced count: %w", err)
	}
	return int(n), valid == 1 && n >= 0, nil
}
