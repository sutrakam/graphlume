package registry

import (
	"context"
	"encoding/json"
	"fmt"
)

// contradictedSQL selects the heuristic call edges a compiler has proven
// false: in a file a compiler read, on a line where the compiler proved a call
// of the same name to a different definition, and proved as many calls of
// that name on the line as the parser recorded, so no call on the line is left
// for the heuristic edge to stand for; and with no compiler edge on the line
// to the heuristic's own target.
//
// Edges are unique per evidence line, so the line is the unit. Measured on
// honojs/hono: `c.header(...)` at middleware/cors/index.ts:161 had an exact
// edge to Context.header and a medium heuristic edge to HonoRequest.header,
// and callers listed both.
//
// It reads edges, not edges_v, whose evidence_file is computed from the file id
// and so has no index: each heuristic edge then read every edge of the run, 850
// CPU seconds of one branch switch in a repository of 4,900 files. It starts
// from the files a compiler read (CROSS JOIN keeps that order) and takes each
// one's edges by its id, and by its path those written before the run held the
// file. The two are separate statements because an OR of them is answered from
// neither index.
//
// `+h.index_run_id`: a file's id belongs to one run, and without the plus the
// planner may read the run's edges instead of the file's.
var contradictedSQL = contradictedIn(`h.evidence_file_id = hf.id AND +h.index_run_id = hf.index_run_id`) + `
	 UNION ALL ` + contradictedIn(`h.evidence_path = hf.path AND h.index_run_id = hf.index_run_id AND h.evidence_file_id IS NULL`)

// contradictedIn is contradictedSQL for the edges h that inFile, a condition on
// h, places in the file hf.
func contradictedIn(inFile string) string {
	return `
	SELECT h.id
	  FROM compiler_coverage cc
	 CROSS JOIN files hf ON hf.id = cc.file_id AND hf.index_run_id = cc.index_run_id
	 CROSS JOIN edges h ON ` + inFile + `
	 CROSS JOIN symbols hd ON hd.id = h.dst_id
	 WHERE cc.index_run_id = ?1
	   AND h.source_id <> 1
	   AND h.kind_id IN (` + callKindIDs + `)
	   AND NOT EXISTS (SELECT 1 FROM (` + provenOnLine + `) p WHERE p.dst_id = h.dst_id)
	   AND EXISTS (SELECT 1 FROM (` + provenOnLine + `) p CROSS JOIN symbols pd ON pd.id = p.dst_id
	         WHERE pd.name = hd.name)
	   AND (SELECT COUNT(*) FROM (` + provenOnLine + `) p CROSS JOIN symbols pd ON pd.id = p.dst_id
	         WHERE pd.name = hd.name) >=
	       (SELECT COUNT(*) FROM symbol_references r
	         WHERE r.index_run_id = h.index_run_id AND r.file_id = hf.id
	           AND r.start_line = h.evidence_line AND r.name = hd.name)
	   AND (?2 IS NULL OR hf.path IN (SELECT value FROM json_each(?2)))`
}

const (
	callKindIDs = `SELECT id FROM edge_kinds WHERE name IN ('CALLS','INSTANTIATES')`

	// provenOnLine lists what the compiler's call edges on the line of the edge
	// h, in the file hf, bind to. source_id = 1 selects idx_edges_compiler.
	provenOnLine = `SELECT dst_id FROM edges
	           WHERE source_id = 1 AND index_run_id = h.index_run_id AND evidence_file_id = hf.id
	             AND evidence_line = h.evidence_line AND kind_id IN (` + callKindIDs + `)
	          UNION ALL
	          SELECT dst_id FROM edges
	           WHERE source_id = 1 AND index_run_id = h.index_run_id AND evidence_file_id IS NULL AND evidence_path = hf.path
	             AND evidence_line = h.evidence_line AND kind_id IN (` + callKindIDs + `)`
)

// WithdrawContradictedCalls removes, run-wide, the heuristic call edges a
// compiler proved false (see contradictedSQL) and re-binds each reference that
// pointed at a removed edge's target, on that line, to the one definition of
// the name the compiler proved there. It returns how many edges went and how
// many references were re-bound.
func (r *Registry) WithdrawContradictedCalls(ctx context.Context, runID int64) (withdrawn, rebound int, err error) {
	return r.withdrawContradicted(ctx, runID, nil)
}

// WithdrawContradictedCallsIn is WithdrawContradictedCalls for the heuristic
// edges whose evidence is in one of paths. The verdict on an edge depends only
// on edges and references of its own line, so withdrawing file by file removes
// exactly what one run-wide call would, provided no later write adds a
// compiler edge on a line already judged; the streaming pass defers files that
// can still get one. An empty paths is a no-op.
func (r *Registry) WithdrawContradictedCallsIn(ctx context.Context, runID int64, paths []string) (withdrawn, rebound int, err error) {
	if len(paths) == 0 {
		return 0, 0, nil
	}
	scope, err := json.Marshal(paths)
	if err != nil {
		return 0, 0, err
	}
	return r.withdrawContradicted(ctx, runID, string(scope))
}

// withdrawContradicted does the work of both; a nil scope is the whole run,
// otherwise it is a JSON array of repository paths. The scope is a bound JSON
// array and not a temp table because the pool hands out connections and a temp
// table belongs to one.
func (r *Registry) withdrawContradicted(ctx context.Context, runID int64, scope any) (withdrawn, rebound int, err error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("registry: withdraw contradicted calls: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS contradicted_edge (id INTEGER PRIMARY KEY)`); err != nil {
		return 0, 0, fmt.Errorf("registry: withdraw contradicted calls: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM contradicted_edge`); err != nil {
		return 0, 0, fmt.Errorf("registry: withdraw contradicted calls: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO contradicted_edge (id) `+contradictedSQL, runID, scope); err != nil { //nolint:gosec // G202: built only from constant SQL
		return 0, 0, fmt.Errorf("registry: withdraw contradicted calls: select: %w", err)
	}

	// Re-bind first, while the removed edges still say which line and which
	// wrong target: a reference on that line spelled like the target and bound
	// to it moves to the single definition of the name the compiler proved
	// there. Where the compiler proved more than one, it is left alone.
	//
	// Driven from the removed edges, the small side, into a table keyed by
	// (file, line, wrong target); the references are then found through
	// idx_refs_file_line. A single UPDATE with a correlated
	// subquery per reference would scan every reference of the run for
	// each removed edge once a compiler withdraws hundreds of them. The joins
	// are CROSS JOINs on purpose, as in structure.go: with no statistics the
	// planner starts from the large edges table and probes the withdrawn ones,
	// 18 s on honojs/hono with nothing to withdraw.
	if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS temp.contradicted_rebind`); err != nil {
		return 0, 0, fmt.Errorf("registry: withdraw contradicted calls: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		CREATE TEMP TABLE contradicted_rebind (
		       file_id INTEGER NOT NULL, line INTEGER NOT NULL, old INTEGER NOT NULL, new INTEGER NOT NULL,
		       PRIMARY KEY (file_id, line, old)) WITHOUT ROWID`); err != nil {
		return 0, 0, fmt.Errorf("registry: withdraw contradicted calls: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO temp.contradicted_rebind (file_id, line, old, new)
		SELECT hf.id, h.evidence_line, h.dst_id, MIN(x.dst_id)
		  FROM contradicted_edge c
		 CROSS JOIN edges_v h ON h.id = c.id
		 CROSS JOIN files hf ON hf.index_run_id = h.index_run_id AND hf.path = h.evidence_file
		 CROSS JOIN symbols hd ON hd.id = h.dst_id
		 CROSS JOIN edges x INDEXED BY idx_edges_evidence
		         ON x.evidence_file_id = hf.id
		        AND x.evidence_line = h.evidence_line AND x.source_id = 1
		        AND x.kind_id IN (SELECT id FROM edge_kinds WHERE name IN ('CALLS','INSTANTIATES'))
		 CROSS JOIN symbols xd ON xd.id = x.dst_id AND xd.name = hd.name
		 GROUP BY hf.id, h.evidence_line, h.dst_id
		HAVING COUNT(DISTINCT x.dst_id) = 1`); err != nil {
		return 0, 0, fmt.Errorf("registry: withdraw contradicted calls: re-bind targets: %w", err)
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE symbol_references
		   SET prior_resolution  = CASE WHEN prior_resolution = '' THEN resolution ELSE prior_resolution END,
		       resolution_source = 'compiler',
		       resolved_symbol_id = (SELECT rb.new FROM temp.contradicted_rebind rb
		                              WHERE rb.file_id = symbol_references.file_id
		                                AND rb.line = symbol_references.start_line
		                                AND rb.old = symbol_references.resolved_symbol_id)
		 WHERE id IN (
		       SELECT r.id FROM temp.contradicted_rebind rb
		         CROSS JOIN symbol_references r INDEXED BY idx_refs_file_line
		                ON r.file_id = rb.file_id AND r.start_line = rb.line
		        WHERE r.index_run_id = ? AND r.resolution = 'resolved'
		          AND r.resolved_symbol_id = rb.old)`, runID)
	if err != nil {
		return 0, 0, fmt.Errorf("registry: withdraw contradicted calls: re-bind: %w", err)
	}
	if n, e := res.RowsAffected(); e == nil {
		rebound = int(n)
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS temp.contradicted_rebind`); err != nil {
		return 0, 0, fmt.Errorf("registry: withdraw contradicted calls: %w", err)
	}
	if _, err := tx.ExecContext(ctx, recordWithdrawal+`e.id IN (SELECT id FROM contradicted_edge)`,
		withdrawnCompilerContradicted, r.now()); err != nil {
		return 0, 0, fmt.Errorf("registry: withdraw contradicted calls: record: %w", err)
	}
	res, err = tx.ExecContext(ctx, `DELETE FROM edges WHERE id IN (SELECT id FROM contradicted_edge)`)
	if err != nil {
		return 0, 0, fmt.Errorf("registry: withdraw contradicted calls: delete: %w", err)
	}
	if n, e := res.RowsAffected(); e == nil {
		withdrawn = int(n)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM contradicted_edge`); err != nil {
		return 0, 0, fmt.Errorf("registry: withdraw contradicted calls: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("registry: withdraw contradicted calls: commit: %w", err)
	}
	return withdrawn, rebound, nil
}
