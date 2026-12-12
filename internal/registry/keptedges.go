package registry

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// RevertKeptCompilerEdges undoes WithKeptGoCompilerEdges for edges no type
// check re-judged: a row the resolver also claimed becomes that claim again,
// and a row only the compiler had is deleted. The run is then what a full
// index without a type check holds. Returns how many rows changed.
func (r *Registry) RevertKeptCompilerEdges(ctx context.Context, runID int64, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: revert kept edges: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	js := jsonIDs(ids)
	//nolint:gosec // G202: SourceID is a constant expression over a column name; values are bound
	a, err := tx.ExecContext(ctx, `
		UPDATE edges SET confidence = prior_confidence, source_id = `+store.SourceID("prior_source")+`,
		       prior_confidence = '', prior_source = ''
		 WHERE index_run_id = ? AND source_id = 1 AND prior_confidence <> ''
		   AND id IN (SELECT value FROM json_each(?))`, runID, js)
	if err != nil {
		return 0, fmt.Errorf("registry: revert kept edges: %w", err)
	}
	d, err := tx.ExecContext(ctx, `
		DELETE FROM edges WHERE index_run_id = ? AND source_id = 1 AND prior_confidence = ''
		   AND id IN (SELECT value FROM json_each(?))`, runID, js)
	if err != nil {
		return 0, fmt.Errorf("registry: revert kept edges: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("registry: revert kept edges: commit: %w", err)
	}
	n1, _ := a.RowsAffected()
	n2, _ := d.RowsAffected()
	return int(n1 + n2), nil
}

// KeptEdgesIn is the ids among ids whose evidence is in one of paths: the
// kept compiler edges a type check over those files re-judged.
func (r *Registry) KeptEdgesIn(ctx context.Context, runID int64, ids []int64, paths []string) ([]int64, error) {
	if len(ids) == 0 || len(paths) == 0 {
		return nil, nil
	}
	pj, err := json.Marshal(paths)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id FROM edges_v
		 WHERE index_run_id = ? AND id IN (SELECT value FROM json_each(?))
		   AND evidence_file IN (SELECT value FROM json_each(?))`, runID, jsonIDs(ids), string(pj))
	if err != nil {
		return nil, fmt.Errorf("registry: kept edges in scope: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
