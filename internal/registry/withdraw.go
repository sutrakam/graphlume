package registry

import (
	"context"
	"fmt"
)

// HeuristicCall is a call edge a heuristic resolver wrote, with what a
// compiler comparison needs to judge it.
type HeuristicCall struct {
	ID       int64
	DstID    int64
	DstPath  string
	DstName  string
	File     string
	Line     int
	Language string
}

// HeuristicCalls lists the CALLS and INSTANTIATES edges that the built-in
// checks and indexers may judge, whose evidence is in a file of the given
// language, in a deterministic order: the ones no compiler vouched for, and
// those written from an imported scip-go index. The second kind is there so
// that when the Go type check and a scip-go index disagree about a call the
// type check, which runs later and judges every call of the file, wins.
func (r *Registry) HeuristicCalls(ctx context.Context, runID int64, language string) ([]HeuristicCall, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.id, e.dst_id, df.path, d.name, e.evidence_file, e.evidence_line
		  FROM edges_v e
		  JOIN files ef ON ef.index_run_id = e.index_run_id AND ef.path = e.evidence_file
		  JOIN symbols d ON d.id = e.dst_id
		  JOIN files df ON df.id = d.file_id
		 WHERE e.index_run_id = ?
		   AND (e.source <> 'compiler' OR e.detail LIKE 'scip: scip-go%')
		   AND e.kind IN ('CALLS','INSTANTIATES') AND ef.language = ?
		 ORDER BY e.id`, runID, language)
	if err != nil {
		return nil, fmt.Errorf("registry: list heuristic calls: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []HeuristicCall
	for rows.Next() {
		var h HeuristicCall
		if err := rows.Scan(&h.ID, &h.DstID, &h.DstPath, &h.DstName, &h.File, &h.Line); err != nil {
			return nil, fmt.Errorf("registry: list heuristic calls: scan: %w", err)
		}
		h.Language = language
		out = append(out, h)
	}
	return out, rows.Err()
}

// Reasons stored in edge_withdrawals.reason.
const (
	withdrawnCompilerProvedFalse  = "compiler-proved-false"
	withdrawnCompilerContradicted = "compiler-contradicted"
)

// recordWithdrawal copies the resolver's claim of the edges about to be
// deleted into edge_withdrawals. The caller appends the WHERE predicate over
// edges e. It is read back by accuracy and precision (accuracy.go).
const recordWithdrawal = `
INSERT OR IGNORE INTO edge_withdrawals(index_run_id, evidence_file, evidence_line, src_id, dst_id, kind,
                                       confidence, source, reason, withdrawn_unix)
SELECT e.index_run_id, e.evidence_file, e.evidence_line, e.src_id, e.dst_id, e.kind,
       ` + resolverConfidence + `, ` + resolverSource + `, ?, ?
  FROM edges_v e
 WHERE `

// DeleteEdges removes edges by id in one transaction and returns how many
// went. It is for edges a compiler has PROVEN false; it is not a general
// purpose delete.
func (r *Registry) DeleteEdges(ctx context.Context, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: delete edges: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// Prepared once: modernc compiles a statement again on every ExecContext,
	// and a compiler import's drop list runs to tens of thousands of edges.
	// Still one edge at a time, in the order given, so which claim
	// edge_withdrawals keeps (INSERT OR IGNORE) is what it always was.
	record, err := tx.PrepareContext(ctx, recordWithdrawal+`e.id = ?`)
	if err != nil {
		return 0, fmt.Errorf("registry: delete edges: prepare: %w", err)
	}
	defer func() { _ = record.Close() }()
	del, err := tx.PrepareContext(ctx, `DELETE FROM edges WHERE id = ?`)
	if err != nil {
		return 0, fmt.Errorf("registry: delete edges: prepare: %w", err)
	}
	defer func() { _ = del.Close() }()
	n := 0
	for _, id := range ids {
		if _, err := record.ExecContext(ctx, withdrawnCompilerProvedFalse, r.now(), id); err != nil {
			return n, fmt.Errorf("registry: record withdrawn edge %d: %w", id, err)
		}
		res, err := del.ExecContext(ctx, id)
		if err != nil {
			return n, fmt.Errorf("registry: delete edge %d: %w", id, err)
		}
		if c, err := res.RowsAffected(); err == nil {
			n += int(c)
		}
	}
	if err := tx.Commit(); err != nil {
		return n, fmt.Errorf("registry: delete edges: commit: %w", err)
	}
	return n, nil
}

// evidenceFileSQL is edges_v's evidence_file for a statement that reads edges
// itself, as e.
const evidenceFileSQL = `COALESCE((SELECT f.path FROM files f WHERE f.id = e.evidence_file_id), e.evidence_path, '')`

// The counts status and init print of a run's compiler proof. They name
// source_id = 1 on edges, so they read the compiler's edges through
// idx_edges_compiler: edges_v's source name reads every edge of the run.
var (
	goTypesCoverageSQL = `
		SELECT count(DISTINCT ` + evidenceFileSQL + `), count(*) FROM edges e
		 WHERE e.index_run_id = ? AND e.source_id = 1 AND e.confidence = 'exact' AND ` + detailIs("e.detail")

	// Per Go file: a code edge seen in it (the first one found settles it), and
	// no edge written under the detail.
	goFilesOnlyGradedSQL = `
		SELECT count(*) FROM files f
		 WHERE f.index_run_id = ? AND f.language = 'go'
		   AND EXISTS (SELECT 1 FROM edges e
		        WHERE e.evidence_file_id = f.id AND e.index_run_id = f.index_run_id
		          AND e.kind_id IN (SELECT id FROM edge_kinds
		               WHERE name IN ('CALLS','REFERENCES','INSTANTIATES','IMPLEMENTS','EXTENDS')))
		   AND NOT EXISTS (SELECT 1 FROM edges e
		        WHERE e.index_run_id = f.index_run_id AND e.evidence_file_id = f.id
		          AND e.source_id = 1 AND ` + detailIs("e.detail") + `)`
)

// GoTypesCoverage reports how much of a run's Go code the built-in type check
// stands behind: the Go files indexed, the files that carry at least one exact
// edge written under detail, and the exact edge count. An edge lowered because
// its proof predates an edit (StaleDetail) is not counted: ProofPending is.
func (r *Registry) GoTypesCoverage(ctx context.Context, runID int64, detail string) (goFiles, checkedFiles, edges int64, err error) {
	if err = r.db.QueryRowContext(ctx,
		`SELECT count(*) FROM files WHERE index_run_id = ? AND language = 'go'`, runID).Scan(&goFiles); err != nil {
		return 0, 0, 0, fmt.Errorf("registry: count go files: %w", err)
	}
	if err = r.db.QueryRowContext(ctx, goTypesCoverageSQL, append([]any{runID}, detailArgs(detail)...)...).Scan(&checkedFiles, &edges); err != nil {
		return 0, 0, 0, fmt.Errorf("registry: count type-checked edges: %w", err)
	}
	return goFiles, checkedFiles, edges, nil
}

// GoFilesWithOnlyGradedCode counts a run's Go files that are the evidence of at
// least one code edge (a call, reference, instantiation, implementation or
// extension) and of no edge written under detail: the files whose code the
// type check left unproven. A file with no code edge has nothing to prove, and
// SQL or messaging edges are not the Go compiler's to prove.
func (r *Registry) GoFilesWithOnlyGradedCode(ctx context.Context, runID int64, detail string) (int64, error) {
	var n int64
	if err := r.db.QueryRowContext(ctx, goFilesOnlyGradedSQL,
		append([]any{runID}, detailArgs(detail)...)...).Scan(&n); err != nil {
		return 0, fmt.Errorf("registry: count go files with only graded code: %w", err)
	}
	return n, nil
}
