package registry

import (
	"context"
	"fmt"
)

// Analyze refreshes SQLite's query-planner statistics.
//
// WHY THIS IS NOT OPTIONAL, measured on a 100k-symbol / 500k-edge graph:
//
// Without `sqlite_stat1`, SQLite's planner guesses index selectivity, and on
// this schema it guesses badly. Two cases found while benchmarking traversal:
//
//   - Filtering by confidence made the planner choose a scan of
//     every edge in the run — roughly 400x slower than running the same query
//     with no filter at all.
//   - Adding ORDER BY src_id to the incoming-neighbour query made it choose
//     idx_edges_src and scan 500,000 rows: 235 ms instead of 1.9 ms.
//
// Both were worked around with INDEXED BY hints, but hints are a blunt tool:
// they pin one plan forever and stop the planner adapting as data changes.
// Statistics fix the cause instead of the symptom.
//
// PRAGMA analysis_limit bounds the work so this stays proportionate. Without
// it, ANALYZE scans entire indexes and a large repository would pay seconds at
// every commit. The limit samples enough rows to get selectivity approximately
// right, which is all the planner needs — the difference between "this index
// matches 1% of rows" and "99%" is what drives the decision, not precision.
func (r *Registry) Analyze(ctx context.Context) error {
	// Run analysis on a dedicated connection so analysis_limit, ANALYZE, and optimize
	// all execute on the exact same connection without being split across pool connections.
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("registry: conn for analyze: %w", err)
	}
	defer func() { _ = conn.Close() }()

	// 400 is SQLite's own documented recommendation for bounded ANALYZE.
	if _, err := conn.ExecContext(ctx, `PRAGMA analysis_limit=400`); err != nil {
		return fmt.Errorf("registry: set analysis limit: %w", err)
	}
	if _, err := conn.ExecContext(ctx, `ANALYZE`); err != nil {
		return fmt.Errorf("registry: analyze: %w", err)
	}
	// Statistics live in sqlite_stat1, and a connection reads them when it
	// loads the schema. ANALYZE reloads them on THIS connection only; other
	// pooled connections keep the reading they loaded until their schema is
	// reloaded (`ANALYZE sqlite_schema` on a connection forces that). PRAGMA
	// optimize below lets SQLite re-analyze tables whose statistics it judges
	// stale; it does not refresh other connections, so the reader pool's idle
	// connections are closed afterwards (store.DB.RecycleIdle).
	if _, err := conn.ExecContext(ctx, `PRAGMA optimize`); err != nil {
		return fmt.Errorf("registry: optimize: %w", err)
	}
	r.db.RecycleIdle()
	return nil
}

// OptimizeFTS merges each full-text index into one segment. It rewrites the
// whole index, so it runs only on request (doctor --vacuum), never on every
// publish; FTS5's automerge keeps the segment count bounded in between.
func (r *Registry) OptimizeFTS(ctx context.Context) error {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: optimize full-text index: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, t := range []string{"files_fts", "defs_fts"} {
		if _, err := tx.ExecContext(ctx, `INSERT INTO `+t+`(`+t+`) VALUES('optimize')`); err != nil { //nolint:gosec // G202: t ranges over the two constant table names in the literal above, never input
			return fmt.Errorf("registry: optimize %s: %w", t, err)
		}
	}
	return tx.Commit()
}
