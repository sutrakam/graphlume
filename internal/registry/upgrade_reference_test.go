package registry

import (
	"context"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The per-edge UpgradeEdges, as it was before batches went through a temp
// table: one INSERT OR IGNORE and, when that found the row, one UPDATE, for
// every edge. Kept as the reference TestUpgradeEdgesMatchesPerEdge holds the
// batched statements to.

// It writes edges directly, the kind, source and evidence file as ids
// (migration 0031): RowsAffected is what it counts by, and a write through
// edges_v's INSTEAD OF triggers reports none.

const rankOfParam = `(CASE ?11 WHEN 'exact' THEN 4 WHEN 'high' THEN 3 ` +
	`WHEN 'medium' THEN 2 WHEN 'low' THEN 1 ELSE 0 END)`

var upgradeSQL = `
	UPDATE edges
	   SET prior_confidence = CASE WHEN prior_confidence = '' THEN confidence
	                               ELSE prior_confidence END,
	       prior_source     = CASE WHEN prior_confidence = '' THEN ` + store.EdgeSourceName("edges") + `
	                               ELSE prior_source END,
	       confidence   = ?1,
	       source_id    = ` + store.SourceID("?2") + `,
	       detail       = ?3,
	       evidence_col = ?4
	 WHERE index_run_id = ?5 AND src_id = ?6 AND dst_id = ?7 AND kind_id = ` + store.KindID("?8") + `
	   AND evidence_file_id IS ` + store.EvidenceFileID("?5", "?9") + `
	   AND evidence_path IS (` + store.EvidencePath("?5", "?9") + `) AND evidence_line = ?10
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
			(index_run_id, src_id, dst_id, kind_id, confidence,
			 evidence_file_id, evidence_path, evidence_line, evidence_col, source_id, detail)
		VALUES (?1, ?2, ?3, `+store.KindID("?4")+`, ?5, `+store.EvidenceFileID("?1", "?6")+`, `+
		store.EvidencePath("?1", "?6")+`, ?7, ?8, `+store.SourceID("?9")+`, ?10)`)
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

		for q, n := range map[string]string{store.EnsureEdgeKindSQL: string(e.Kind), store.EnsureEdgeSourceSQL: string(e.Evidence.Source)} {
			if _, err := tx.ExecContext(ctx, q, n); err != nil {
				return st, err
			}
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
