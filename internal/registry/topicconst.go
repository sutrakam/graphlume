package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/sutrakam/graphlume/pkg/model"
)

// InnermostDefinitionAt is the function or method of the file at path whose
// lines hold line, the innermost when several do; 0 when none does.
func (r *Registry) InnermostDefinitionAt(ctx context.Context, runID int64, path string, line int) (int64, error) {
	var id int64
	err := r.db.QueryRowContext(ctx, `
		SELECT s.id
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND f.path = ?
		   AND s.kind IN ('function', 'method')
		   AND s.start_line <= ? AND s.end_line >= ?
		 ORDER BY s.start_line DESC, s.end_line ASC, s.id
		 LIMIT 1`, runID, path, line, line).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("registry: definition at %s:%d: %w", path, line, err)
	}
	return id, nil
}

// EventSymbolID is the event node with the given FQN; 0 when the run has none.
func (r *Registry) EventSymbolID(ctx context.Context, runID int64, fqn string) (int64, error) {
	var id int64
	err := r.db.QueryRowContext(ctx, `
		SELECT id FROM symbols
		 WHERE index_run_id = ? AND fqn = ? AND kind = ?
		 ORDER BY id LIMIT 1`, runID, fqn, string(model.KindEvent)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("registry: event %s: %w", fqn, err)
	}
	return id, nil
}

// ReplacePassEdges makes the edges of the run into the nodes whose FQN starts
// with dstPrefix and whose detail starts with prefix exactly edges: one an
// earlier run wrote that this one does not make is removed, and the new ones
// are added. Each edge's detail must start with prefix, so a later run can
// take it back. The read goes through the destination nodes' edges.
func (r *Registry) ReplacePassEdges(ctx context.Context, runID int64, dstPrefix, prefix string, edges []model.Edge) (added, removed int, err error) {
	type key struct {
		src, dst int64
		kind     string
		path     string
		line     int
	}
	want := map[key]bool{}
	for _, e := range edges {
		want[key{e.SrcID, e.DstID, string(e.Kind), e.Evidence.FilePath, e.Evidence.Range.Start.Line}] = true
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, src_id, dst_id, kind, evidence_file, evidence_line
		  FROM edges_v
		 WHERE index_run_id = ? AND detail >= ? AND detail < ?`, runID, prefix, prefix+"￿")
	if err != nil {
		return 0, 0, fmt.Errorf("registry: read pass edges: %w", err)
	}
	var stale []int64
	have := map[key]bool{}
	for rows.Next() {
		var id int64
		var k key
		if err := rows.Scan(&id, &k.src, &k.dst, &k.kind, &k.path, &k.line); err != nil {
			_ = rows.Close()
			return 0, 0, err
		}
		if want[k] && !have[k] {
			have[k] = true
			continue
		}
		stale = append(stale, id)
	}
	if err := rows.Close(); err != nil {
		return 0, 0, err
	}
	if len(stale) > 0 {
		tx, err := r.db.BeginWrite(ctx)
		if err != nil {
			return 0, 0, fmt.Errorf("registry: remove pass edges: begin: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM edges WHERE id IN (SELECT value FROM json_each(?))`, jsonIDs(stale)); err != nil {
			_ = tx.Rollback()
			return 0, 0, fmt.Errorf("registry: remove pass edges: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return 0, 0, err
		}
	}
	var fresh []model.Edge
	for _, e := range edges {
		if !have[key{e.SrcID, e.DstID, string(e.Kind), e.Evidence.FilePath, e.Evidence.Range.Start.Line}] {
			fresh = append(fresh, e)
		}
	}
	added, err = r.AddResolvedEdges(ctx, runID, fresh)
	return added, len(stale), err
}
