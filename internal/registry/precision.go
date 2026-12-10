package registry

import (
	"context"
	"fmt"
)

// PrecisionRow is the agreement between the heuristic resolver and a
// compiler-backed index, for one confidence tier.
type PrecisionRow struct {
	Confidence string
	Judged     int64 // heuristic edges a compiler fact could adjudicate
	Agree      int64 // …of which the compiler resolved to the same definition
	Disagree   int64
}

// Precision is Agree over Judged, or 0 when nothing was judgeable.
func (r PrecisionRow) Precision() float64 {
	if r.Judged == 0 {
		return 0
	}
	return float64(r.Agree) / float64(r.Judged)
}

// PrecisionReport is the whole comparison plus what it could not cover.
type PrecisionReport struct {
	Rows []PrecisionRow

	// HeuristicEdges is every CALLS edge the resolver produced.
	HeuristicEdges int64
	// CompilerEdges is every fact imported from the compiler-backed index.
	CompilerEdges int64
	// AmbiguousLines are lines the compiler resolved to more than one target,
	// excluded from judgement because which one the heuristic "should" have
	// picked is not defined.
	AmbiguousLines int64
	// JudgeableLines are lines the compiler resolved to exactly one target.
	JudgeableLines int64
}

// ResolutionPrecision measures the heuristic resolver against compiler facts
// already imported into the same run.
//
// This is the number the accuracy claim rests on, so the method matters as much
// as the result.
//
// WHAT IS COMPARED. A heuristic CALLS edge is adjudicated by asking the
// compiler what the reference at that source position resolves to. Agreement
// means both name the same definition.
//
// WHY BY LINE, NOT BY COLUMN. The two tools do not share a column convention:
// for `svc.Method()` the resolver records the column of `svc` and scip-go
// records the column of `Method`, and the gap varies with the receiver's name,
// so exact column matching silently discards two thirds of the comparison
// (5,805 judgeable edges became 3,541). Matching by line alone is instead too
// generous, because a quarter of referenced lines carry more than one target.
//
// So judgement is restricted to lines where the compiler resolved EXACTLY ONE
// distinct target. There, the answer is unambiguous whatever either tool
// believes about columns. Everything else is reported as uncovered rather than
// scored, because a measurement that quietly counts the cases it cannot decide
// is worse than a smaller one that says so.
//
// WHAT THE RESOLVER CLAIMED, NOT WHAT THE ROW NOW SAYS. UpgradeEdges rewrites a
// weaker edge in place, so a call the resolver got right is rewritten to
// source='compiler' the moment a compiler fact confirms it — and reading
// source='source_code' off the live row would then count only the calls it got
// WRONG. Migration 0001 preserves the overwritten claim; resolverSource and
// resolverConfidence below are the only correct way to read it back.
//
// AccuracyAdjudication, in this package, reads the same pair through the same
// two constants rather than through a second spelling of them. It does not carry
// its own copy in internal/cli;
// TestResolverClaimPredicatesAgree asserts the two READINGS
// agree rather than that two strings match.
//
// WHAT THIS IS NOT. It is not recall. SCIP records that one symbol references
// another, not that it calls it, so the compiler's edge set is a superset of
// the resolver's by construction and dividing by it would understate the
// resolver for doing exactly what it was designed to do.
const (
	resolverSource     = `(CASE WHEN e.prior_source <> '' THEN e.prior_source ELSE e.source END)`
	resolverConfidence = `(CASE WHEN e.prior_source <> '' THEN e.prior_confidence ELSE e.confidence END)`
	// resolverSourceOfEdge is resolverSource on the edges table itself, whose
	// source is an id (migration 0031).
	resolverSourceOfEdge = `(CASE WHEN e.prior_source <> '' THEN e.prior_source ELSE ` + edgeSourceOfE + ` END)`
	edgeSourceOfE        = `(SELECT name FROM edge_sources WHERE id = e.source_id)`
	// compilerSourceID is edge_sources.id of 'compiler' (store.SourceCompilerID).
	compilerSourceID = `1`
)

func (r *Registry) ResolutionPrecision(ctx context.Context, runID int64) (PrecisionReport, error) {
	var rep PrecisionReport

	counts := []struct {
		dst   *int64
		query string
	}{
		{&rep.HeuristicEdges, `SELECT
		     (SELECT COUNT(*) FROM edges_v e
		       WHERE e.index_run_id = ?1 AND e.kind IN ('CALLS', 'INSTANTIATES')
		         AND ` + resolverSource + ` = 'source_code')
		   + (SELECT COUNT(*) FROM edge_withdrawals w
		       WHERE w.index_run_id = ?1 AND w.kind IN ('CALLS', 'INSTANTIATES') AND w.source = 'source_code' AND w.reason NOT LIKE 'declared-disputed%')`},
		{&rep.CompilerEdges, `SELECT COUNT(*) FROM edges_v
		   WHERE index_run_id = ? AND source = 'compiler'`},
		{&rep.JudgeableLines, `SELECT COUNT(*) FROM (
		     SELECT 1 FROM edges_v WHERE index_run_id = ? AND source = 'compiler'
		      GROUP BY evidence_file, evidence_line HAVING COUNT(DISTINCT dst_id) = 1)`},
		{&rep.AmbiguousLines, `SELECT COUNT(*) FROM (
		     SELECT 1 FROM edges_v WHERE index_run_id = ? AND source = 'compiler'
		      GROUP BY evidence_file, evidence_line HAVING COUNT(DISTINCT dst_id) > 1)`},
	}
	for _, c := range counts {
		if err := r.db.QueryRowContext(ctx, c.query, runID).Scan(c.dst); err != nil {
			return rep, fmt.Errorf("registry: resolution precision: %w", err)
		}
	}

	rows, err := r.db.QueryContext(ctx, `
		WITH unambiguous AS (
		    SELECT evidence_file AS f, evidence_line AS l, MIN(dst_id) AS dst
		      FROM edges_v
		     WHERE index_run_id = ? AND source = 'compiler'
		     GROUP BY evidence_file, evidence_line
		    HAVING COUNT(DISTINCT dst_id) = 1),
		heuristic AS (
		    SELECT e.dst_id, `+resolverConfidence+` AS confidence,
		           e.evidence_file AS f, e.evidence_line AS l, hs.name AS name
		      FROM edges_v e
		      JOIN symbols hs ON hs.id = e.dst_id
		     WHERE e.index_run_id = ? AND e.kind IN ('CALLS', 'INSTANTIATES')
		       AND `+resolverSource+` = 'source_code'
		    -- A claim a compiler withdrew is still the resolver's answer; see
		    -- edge_withdrawals and accuracyCTE.
		    UNION ALL
		    SELECT w.dst_id, w.confidence, w.evidence_file, w.evidence_line, hs.name
		      FROM edge_withdrawals w
		      JOIN symbols hs ON hs.id = w.dst_id
		     WHERE w.index_run_id = ? AND w.kind IN ('CALLS', 'INSTANTIATES') AND w.source = 'source_code' AND w.reason NOT LIKE 'declared-disputed%'),
		judged AS (
		    -- An edge is judged only against a compiler fact about the SAME
		    -- NAME. A line's one fact may be about the receiver of a call, and
		    -- an edge to the callee is neither confirmed nor refuted by it.
		    -- See accuracyCTE in accuracy.go.
		    SELECT h.confidence, (h.dst_id = u.dst) AS agrees
		      FROM heuristic h
		      JOIN unambiguous u ON u.f = h.f AND u.l = h.l
		      JOIN symbols us ON us.id = u.dst AND us.name = h.name)
		SELECT confidence, COUNT(*), SUM(agrees)
		  FROM judged
		 GROUP BY confidence
		 ORDER BY confidence`, runID, runID, runID)
	if err != nil {
		return rep, fmt.Errorf("registry: resolution precision: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var row PrecisionRow
		if err := rows.Scan(&row.Confidence, &row.Judged, &row.Agree); err != nil {
			return rep, err
		}
		row.Disagree = row.Judged - row.Agree
		rep.Rows = append(rep.Rows, row)
	}
	return rep, rows.Err()
}
