package registry

import (
	"context"
	"fmt"
)

// RevertKeptCompilerEdges undoes WithKeptGoCompilerEdges for edges no type
// check re-judged: a row the resolver also claimed becomes that claim again,
// and a row only the compiler had is deleted. The run is then what a full
// index without a type check holds. Returns how many rows changed.
func (r *Registry) RevertKeptCompilerEdges(ctx context.Context, runID int64, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("registry: revert kept edges: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	js := jsonIDs(ids)
	a, err := tx.ExecContext(ctx, `
		UPDATE edges SET confidence = prior_confidence, source = prior_source,
		       prior_confidence = '', prior_source = ''
		 WHERE index_run_id = ? AND source = 'compiler' AND prior_confidence <> ''
		   AND id IN (SELECT value FROM json_each(?))`, runID, js)
	if err != nil {
		return 0, fmt.Errorf("registry: revert kept edges: %w", err)
	}
	d, err := tx.ExecContext(ctx, `
		DELETE FROM edges WHERE index_run_id = ? AND source = 'compiler' AND prior_confidence = ''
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
