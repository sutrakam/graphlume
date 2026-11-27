package registry

import (
	"context"
	"fmt"
)

// Reads for the dependency signatures a context pack attaches: the calls a
// cited definition makes that did not bind inside the repository, and the
// imports of the file they are in, from which internal/deps works out which
// dependency's symbol each call names.

// UnboundCall is one call that did not bind to a definition in this
// repository, in a file of a given language.
type UnboundCall struct {
	File         string
	Language     string
	Line         int
	Name         string
	Receiver     string
	ReceiverKind string
}

// UnboundCallsInDefinition returns the unbound calls inside the definition
// that starts at line of the file at path: from that line to the furthest end
// line of the definitions starting there. A line of 0 reads the whole file.
// The order is line, column and reference id; at most limit rows, and
// truncated is true when more existed.
func (r *Registry) UnboundCallsInDefinition(ctx context.Context, runID int64, path string, line, limit int) (
	calls []UnboundCall, truncated bool, err error,
) {
	if limit <= 0 {
		limit = 1000
	}
	end := 1 << 30
	if line > 0 {
		var n int
		if err := r.db.QueryRowContext(ctx, `
			SELECT coalesce(max(s.end_line), 0)
			  FROM symbols s JOIN files f ON f.id = s.file_id
			 WHERE s.index_run_id = ? AND f.path = ? AND s.start_line = ?`, runID, path, line).Scan(&n); err != nil {
			return nil, false, fmt.Errorf("registry: unbound calls: definition range: %w", err)
		}
		if n < line {
			n = line
		}
		end = n
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT f.path, f.language, r.start_line, r.name, r.receiver, r.receiver_kind
		  FROM symbol_references r JOIN files f ON f.id = r.file_id
		 WHERE r.index_run_id = ? AND f.path = ?
		   AND r.kind LIKE 'reference.call%'
		   AND r.resolution <> 'resolved'
		   AND r.start_line BETWEEN ? AND ?
		 ORDER BY r.start_line, r.start_col, r.id
		 LIMIT ?`, runID, path, line, end, limit+1)
	if err != nil {
		return nil, false, fmt.Errorf("registry: unbound calls: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var c UnboundCall
		if err := rows.Scan(&c.File, &c.Language, &c.Line, &c.Name, &c.Receiver, &c.ReceiverKind); err != nil {
			return nil, false, fmt.Errorf("registry: unbound calls: scan: %w", err)
		}
		calls = append(calls, c)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("registry: unbound calls: %w", err)
	}
	if len(calls) > limit {
		calls, truncated = calls[:limit], true
	}
	return calls, truncated, nil
}

// ImportsOfFile returns the imports recorded for the file at path in one
// run, ordered by path and alias.
func (r *Registry) ImportsOfFile(ctx context.Context, runID int64, path string) ([]Import, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT i.file_id, i.path, i.alias, i.start_line
		  FROM file_imports i JOIN files f ON f.id = i.file_id
		 WHERE i.index_run_id = ? AND f.path = ?
		 ORDER BY i.path, i.alias`, runID, path)
	if err != nil {
		return nil, fmt.Errorf("registry: imports of %s: %w", path, err)
	}
	defer func() { _ = rows.Close() }()
	var out []Import
	for rows.Next() {
		var imp Import
		if err := rows.Scan(&imp.FileID, &imp.Path, &imp.Alias, &imp.Line); err != nil {
			return nil, fmt.Errorf("registry: imports of %s: scan: %w", path, err)
		}
		out = append(out, imp)
	}
	return out, rows.Err()
}
