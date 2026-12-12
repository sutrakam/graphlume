package registry

import (
	"context"
	"fmt"
)

// AmbiguousName is a spelling whose references matched several definitions
// with none chosen, and how many references that left unbound.
type AmbiguousName struct {
	Name       string
	References int64
}

// IsolatedSymbol is a definition no relationship starts or ends at.
type IsolatedSymbol struct {
	Name string
	Kind string
	Path string
	Line int
}

// AmbiguousNames returns the names with the most ambiguous references in the
// run, most first, ties by name. Read from idx_refs_name_binding.
func (r *Registry) AmbiguousNames(ctx context.Context, runID int64, limit int) ([]AmbiguousName, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT sr.name, COUNT(*) AS n
		  FROM symbol_references sr INDEXED BY idx_refs_name_binding
		 WHERE sr.index_run_id = ? AND sr.resolution = 'ambiguous'
		 GROUP BY sr.name
		 ORDER BY n DESC, sr.name
		 LIMIT ?`, runID, limit)
	if err != nil {
		return nil, fmt.Errorf("registry: ambiguous names: %w", err)
	}
	defer rows.Close()
	var out []AmbiguousName
	for rows.Next() {
		var a AmbiguousName
		if err := rows.Scan(&a.Name, &a.References); err != nil {
			return nil, fmt.Errorf("registry: ambiguous names: scan: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// IsolatedSymbols returns functions, methods and classes that no relationship
// touches, in path order, at most limit of them. Test files are left out: a
// test is isolated by design.
func (r *Registry) IsolatedSymbols(ctx context.Context, runID int64, limit int) ([]IsolatedSymbol, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.name, s.kind, f.path, s.start_line
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ?
		   AND s.kind IN ('function','method','class')
		   AND f.path NOT LIKE '%\_test.%' ESCAPE '\'
		   AND f.path NOT LIKE '%/test/%' AND f.path NOT LIKE '%/tests/%'
		   AND NOT EXISTS (SELECT 1 FROM edges e INDEXED BY idx_edges_src
		                    WHERE e.src_id = s.id AND e.index_run_id = ?)
		   AND NOT EXISTS (SELECT 1 FROM edges e INDEXED BY idx_edges_dst
		                    WHERE e.dst_id = s.id AND e.index_run_id = ?)
		 ORDER BY f.path, s.start_line
		 LIMIT ?`, runID, runID, runID, limit)
	if err != nil {
		return nil, fmt.Errorf("registry: isolated symbols: %w", err)
	}
	defer rows.Close()
	var out []IsolatedSymbol
	for rows.Next() {
		var s IsolatedSymbol
		if err := rows.Scan(&s.Name, &s.Kind, &s.Path, &s.Line); err != nil {
			return nil, fmt.Errorf("registry: isolated symbols: scan: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
