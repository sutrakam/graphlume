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

// definitionEndsSQL is the furthest end line of the definitions starting on
// each line of one file. It starts from the file (UNIQUE (index_run_id, path))
// and reads that file's symbols by file id. Joined from the symbol side, the
// planner chose idx_symbols_name (index_run_id=?) and walked every symbol of
// the run: 0.38 s a read on a 396,616-symbol index, once per cited definition.
const definitionEndsSQL = `
	SELECT s.start_line, max(s.end_line)
	  FROM files f
	  CROSS JOIN symbols s INDEXED BY idx_symbols_file_name ON s.file_id = f.id
	 WHERE f.index_run_id = ? AND f.path = ? AND s.index_run_id = ?
	 GROUP BY s.start_line`

// unboundCallsSQL is the unbound calls of one file between two lines.
const unboundCallsSQL = `
	SELECT f.path, f.language, r.start_line, r.name, r.receiver, r.receiver_kind
	  FROM files f
	  CROSS JOIN symbol_references r INDEXED BY idx_refs_file_line ON r.file_id = f.id
	 WHERE f.index_run_id = ? AND f.path = ? AND r.index_run_id = ?
	   AND r.start_line BETWEEN ? AND ?
	   AND r.kind LIKE 'reference.call%'
	   AND r.resolution <> 'resolved'
	 ORDER BY r.start_line, r.start_col, r.id
	 LIMIT ?`

// UnboundCallsInDefinition returns the unbound calls inside the definition
// that starts at line of the file at path: from that line to the furthest end
// line of the definitions starting there. A line of 0 reads the whole file.
// The order is line, column and reference id; at most limit rows, and
// truncated is true when more existed.
func (r *Registry) UnboundCallsInDefinition(ctx context.Context, runID int64, path string, line, limit int) (
	calls []UnboundCall, truncated bool, err error,
) {
	if line < 0 {
		line = 0
	}
	byLine, trunc, err := r.UnboundCallsInDefinitions(ctx, runID, path, []int{line}, limit)
	if err != nil {
		return nil, false, err
	}
	return byLine[line], trunc[line], nil
}

// UnboundCallsInDefinitions is UnboundCallsInDefinition for several
// definitions of one file: one read for their end lines, then one indexed
// range read each. Keyed by start line; at most limit calls per definition.
func (r *Registry) UnboundCallsInDefinitions(ctx context.Context, runID int64, path string, lines []int, limit int) (
	calls map[int][]UnboundCall, truncated map[int]bool, err error,
) {
	if limit <= 0 {
		limit = 1000
	}
	calls, truncated = map[int][]UnboundCall{}, map[int]bool{}
	spans := map[int]int{} // start line -> end line
	for _, l := range lines {
		if l <= 0 {
			spans[0] = 1 << 30
		} else {
			spans[l] = l
		}
	}
	if len(spans) > 1 || spans[0] == 0 {
		rows, err := r.db.QueryContext(ctx, definitionEndsSQL, runID, path, runID)
		if err != nil {
			return nil, nil, fmt.Errorf("registry: unbound calls: definition range: %w", err)
		}
		for rows.Next() {
			var start, end int
			if err := rows.Scan(&start, &end); err != nil {
				_ = rows.Close()
				return nil, nil, fmt.Errorf("registry: unbound calls: definition range: scan: %w", err)
			}
			if cur, ok := spans[start]; ok && start > 0 && end > cur {
				spans[start] = end
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, nil, fmt.Errorf("registry: unbound calls: definition range: %w", err)
		}
		_ = rows.Close()
	}
	for start, end := range spans {
		found, err := r.unboundCallsBetween(ctx, runID, path, start, end, limit+1)
		if err != nil {
			return nil, nil, err
		}
		if len(found) > limit {
			found, truncated[start] = found[:limit], true
		}
		calls[start] = found
	}
	return calls, truncated, nil
}

func (r *Registry) unboundCallsBetween(ctx context.Context, runID int64, path string, from, to, limit int) ([]UnboundCall, error) {
	rows, err := r.db.QueryContext(ctx, unboundCallsSQL, runID, path, runID, from, to, limit)
	if err != nil {
		return nil, fmt.Errorf("registry: unbound calls: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []UnboundCall
	for rows.Next() {
		var c UnboundCall
		if err := rows.Scan(&c.File, &c.Language, &c.Line, &c.Name, &c.Receiver, &c.ReceiverKind); err != nil {
			return nil, fmt.Errorf("registry: unbound calls: scan: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("registry: unbound calls: %w", err)
	}
	return out, nil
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
