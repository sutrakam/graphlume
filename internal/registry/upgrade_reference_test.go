package registry

import (
	"context"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The per-edge UpgradeEdges, as it was before batches went through a temp
// table: one INSERT OR IGNORE and, when that found the row, one UPDATE, for
// every edge. Kept as the reference TestUpgradeEdgesMatchesPerEdge holds the
// batched statements to.

const rankOfParam = `(CASE ? WHEN 'exact' THEN 4 WHEN 'high' THEN 3 ` +
	`WHEN 'medium' THEN 2 WHEN 'low' THEN 1 ELSE 0 END)`

const upgradeSQL = `
	UPDATE edges
	   SET prior_confidence = CASE WHEN prior_confidence = '' THEN confidence
	                               ELSE prior_confidence END,
	       prior_source     = CASE WHEN prior_confidence = '' THEN source
	                               ELSE prior_source END,
	       confidence   = ?,
	       source       = ?,
	       detail       = ?,
	       evidence_col = ?
	 WHERE index_run_id = ? AND src_id = ? AND dst_id = ? AND kind = ?
	   AND evidence_file = ? AND evidence_line = ?
	   AND ` + rankOfParam + ` > ` + rankOfStored

func (r *Registry) upgradeEdgesPerEdge(ctx context.Context, runID int64, edges []model.Edge) (UpgradeStats, error) {
	var st UpgradeStats
	if len(edges) == 0 {
		return st, nil
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return st, fmt.Errorf("registry: upgrade edges: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	insert, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO edges
			(index_run_id, src_id, dst_id, kind, confidence,
			 evidence_file, evidence_line, evidence_col, source, detail)
		VALUES (?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return st, fmt.Errorf("registry: upgrade edges: prepare insert: %w", err)
	}
	defer func() { _ = insert.Close() }()

	upd, err := tx.PrepareContext(ctx, upgradeSQL)
	if err != nil {
		return st, fmt.Errorf("registry: upgrade edges: prepare update: %w", err)
	}
	defer func() { _ = upd.Close() }()

	for i := range edges {
		e := edges[i]
		e.IndexRunID = runID
		if err := e.Validate(); err != nil {
			return st, fmt.Errorf("registry: refusing invalid edge: %w", err)
		}

		res, err := insert.ExecContext(ctx,
			runID, e.SrcID, e.DstID, string(e.Kind), string(e.Confidence),
			e.Evidence.FilePath, e.Evidence.Range.Start.Line, e.Evidence.Range.Start.Col,
			string(e.Evidence.Source), e.Evidence.Detail)
		if err != nil {
			return st, fmt.Errorf("registry: insert edge %d->%d: %w", e.SrcID, e.DstID, err)
		}
		if n, err := res.RowsAffected(); err == nil && n > 0 {
			st.Inserted++
			continue
		}

		res, err = upd.ExecContext(ctx,
			string(e.Confidence), string(e.Evidence.Source), e.Evidence.Detail,
			e.Evidence.Range.Start.Col,
			runID, e.SrcID, e.DstID, string(e.Kind),
			e.Evidence.FilePath, e.Evidence.Range.Start.Line,
			string(e.Confidence))
		if err != nil {
			return st, fmt.Errorf("registry: upgrade edge %d->%d: %w", e.SrcID, e.DstID, err)
		}
		if n, err := res.RowsAffected(); err == nil && n > 0 {
			st.Upgraded++
		} else {
			st.Unchanged++
		}
	}

	if err := tx.Commit(); err != nil {
		return st, fmt.Errorf("registry: upgrade edges: commit: %w", err)
	}
	return st, nil
}
