package registry

import (
	"context"
	"fmt"

	"github.com/sutrakam/graphlume/internal/store"
)

// scipDetail opens the detail of every edge an imported SCIP index wrote
// (scip.Tool.Detail), and of no other: the Go type check and the language
// servers write their own.
const scipDetail = "scip: "

// SCIPEdge is one edge an import of a SCIP index left in the run.
type SCIPEdge struct {
	ID, Src, Dst int64
	Kind         string
	FileID       int64
	Line         int
}

// scipEdgesSQL reads a run's compiler edges once, through their own index.
const scipEdgesSQL = `
	SELECT e.id, e.src_id, e.dst_id, k.name, e.evidence_file_id, e.evidence_line
	  FROM edges e INDEXED BY idx_edges_compiler
	 CROSS JOIN edge_kinds k ON k.id = e.kind_id
	 WHERE e.index_run_id = ? AND e.source_id = 1 AND e.evidence_file_id IS NOT NULL
	   AND substr(e.detail, 1, 6) = '` + scipDetail + `'`

// EachSCIPEdge calls fn with every edge of the run a SCIP import wrote,
// lowered since or not.
func (r *Registry) EachSCIPEdge(ctx context.Context, runID int64, fn func(SCIPEdge)) error {
	rows, err := r.db.QueryContext(ctx, scipEdgesSQL, runID)
	if err != nil {
		return fmt.Errorf("registry: list scip edges: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var e SCIPEdge
		if err := rows.Scan(&e.ID, &e.Src, &e.Dst, &e.Kind, &e.FileID, &e.Line); err != nil {
			return fmt.Errorf("registry: list scip edges: scan: %w", err)
		}
		fn(e)
	}
	return rows.Err()
}

// The statements of WithdrawSCIPEdges. The edges are read by id into a temp
// table, and everything else is found from it: a line's references through
// idx_refs_file_line and its withdrawals through their primary key.
//
//nolint:gosec // G202: built only from constant SQL expressions
var (
	unprovenTableSQL = []string{
		`DROP TABLE IF EXISTS temp.unproven_edge`,
		`CREATE TEMP TABLE unproven_edge (id INTEGER PRIMARY KEY, file_id INTEGER NOT NULL, path TEXT NOT NULL,
		        line INTEGER NOT NULL, dst INTEGER NOT NULL, upgraded INTEGER NOT NULL)`,
		`CREATE INDEX temp.unproven_line ON unproven_edge (file_id, line)`,
	}

	unprovenSelectSQL = `
		INSERT INTO temp.unproven_edge (id, file_id, path, line, dst, upgraded)
		SELECT e.id, e.evidence_file_id, f.path, e.evidence_line, e.dst_id, e.prior_confidence <> ''
		  FROM json_each(?2) j
		 CROSS JOIN edges e ON e.id = j.value
		 CROSS JOIN files f ON f.id = e.evidence_file_id
		 WHERE e.index_run_id = ?1 AND e.source_id = 1 AND substr(e.detail, 1, 6) = '` + scipDetail + `'`

	unprovenForgetSQL = `
		DELETE FROM edge_withdrawals
		 WHERE index_run_id = ?1 AND (evidence_file, evidence_line) IN (SELECT path, line FROM temp.unproven_edge)`

	unprovenRestoreSQL = `
		UPDATE edges
		   SET confidence = prior_confidence, source_id = ` + store.SourceID("prior_source") + `,
		       detail = prior_detail, prior_confidence = '', prior_source = '', prior_detail = ''
		 WHERE id IN (SELECT id FROM temp.unproven_edge WHERE upgraded)`

	unprovenDeleteSQL = `DELETE FROM edges WHERE id IN (SELECT id FROM temp.unproven_edge WHERE NOT upgraded)`

	// A reference the compiler had settled on such a line is the resolver's
	// again. It is pointed at the restored edge of its name first, which is
	// how resetResolutions tells the edges a reference accounts for.
	unprovenReferencesSQL = `
		UPDATE symbol_references
		   SET resolution = 'resolved', resolution_source = '', prior_resolution = '',
		       resolved_symbol_id = COALESCE((
		           SELECT MIN(u.dst) FROM temp.unproven_edge u JOIN symbols s ON s.id = u.dst
		            WHERE u.file_id = symbol_references.file_id AND u.line = symbol_references.start_line
		              AND u.upgraded AND s.name = symbol_references.name), resolved_symbol_id)
		 WHERE id IN (
		       SELECT r.id FROM temp.unproven_edge u
		        CROSS JOIN symbol_references r INDEXED BY idx_refs_file_line
		           ON r.file_id = u.file_id AND r.start_line = u.line
		        WHERE r.resolution_source = 'compiler')`
)

// WithdrawSCIPEdges takes back the edges ids names, which SCIP imports wrote
// and no index proves now, and returns the references of their files to
// pending, so that resolving those files writes what a new index of them
// would hold. An edge the resolver had claimed first becomes that claim until
// then. It returns how many edges went and the files to resolve.
//
// The whole file is returned, not the line: what one call is bound to can
// depend on another call of the file. References and edges a compiler still
// proves keep both. An id that is gone, or is not such an edge, is passed
// over. All of it is one transaction: no reader sees a call with neither its
// edge nor a pending reference.
func (r *Registry) WithdrawSCIPEdges(ctx context.Context, runID int64, ids []int64) (withdrawn int, fileIDs []int64, err error) {
	if len(ids) == 0 {
		return 0, nil, nil
	}
	fail := func(err error) (int, []int64, error) {
		return 0, nil, fmt.Errorf("registry: withdraw scip edges: %w", err)
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range unprovenTableSQL {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fail(err)
		}
	}
	res, err := tx.ExecContext(ctx, unprovenSelectSQL, runID, jsonIDs(ids))
	if err != nil {
		return fail(err)
	}
	n, _ := res.RowsAffected()
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT file_id FROM temp.unproven_edge ORDER BY file_id`)
	if err != nil {
		return fail(err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return fail(err)
		}
		fileIDs = append(fileIDs, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fail(err)
	}
	_ = rows.Close()
	if _, err := tx.ExecContext(ctx, unprovenForgetSQL, runID); err != nil {
		return fail(err)
	}
	for _, q := range []string{unprovenRestoreSQL, unprovenDeleteSQL, unprovenReferencesSQL} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fail(err)
		}
	}
	if _, _, err := resetFilesTx(ctx, tx, runID, fileIDs); err != nil {
		return fail(err)
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS temp.unproven_edge`); err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return int(n), fileIDs, nil
}
