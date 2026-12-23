package registry

import (
	"context"
	"fmt"
)

// SymbolsInScope lists definitions narrowed only by kind and path prefix, with
// no name: the listing behind symbol called without a name. Ordered by path,
// line then id so a page boundary is stable. It returns up to limit rows after
// skipping offset, and whether more rows follow.
func (r *Registry) SymbolsInScope(ctx context.Context, runID int64, kind, within string, limit, offset int) ([]SymbolHit, bool, error) {
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	q := `
		SELECT s.id, s.name, s.fqn, s.kind, f.path, s.start_line, s.end_line,
		       s.confidence, s.source, s.exported, COALESCE(s.signature, '')
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind <> 'file'`
	args := []any{runID}
	if kind != "" {
		q += ` AND s.kind = ?`
		args = append(args, kind)
	}
	if w, wargs := withinColumnSQL("f.path", within); w != "" {
		q += w
		args = append(args, wargs...)
	}
	q += ` ORDER BY f.path, s.start_line, s.id LIMIT ? OFFSET ?`
	args = append(args, limit+1, offset)
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, false, fmt.Errorf("registry: symbols in scope: %w", err)
	}
	defer rows.Close()
	var out []SymbolHit
	for rows.Next() {
		var h SymbolHit
		var exported int
		if err := rows.Scan(&h.ID, &h.Name, &h.FQN, &h.Kind, &h.FilePath,
			&h.StartLine, &h.EndLine, &h.Confidence, &h.Source, &exported, &h.Signature); err != nil {
			return nil, false, err
		}
		h.Exported = exported == 1
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, nil
}
