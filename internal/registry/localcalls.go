package registry

import (
	"context"
	"encoding/json"
	"fmt"
)

// LocalCall is a reference the resolver bound to a definition, written at a
// position where a compiler resolved the callee to a local variable, a
// parameter or an inner function that the same file declares.
type LocalCall struct {
	RefID int64
	// DefLine is the line the local is declared on.
	DefLine int
}

// DisprovedByLocals returns, of the bound references in calls, the ones whose
// binding the compiler's answer rules out, and the resolver's call edges that
// stand for nothing else.
//
// Two bindings agree with the answer and are left alone. The local may BE the
// definition: a function written inside another is a local to the compiler and
// a definition here, so a target in the same file whose lines hold the
// declaration is kept. And the local may be the name an import binds, as in
// `const { send } = require("./a")`: a compiler sees a constant there, and the
// resolver followed the import.
//
// An edge goes only when no other reference on its line is bound to its target.
func (r *Registry) DisprovedByLocals(ctx context.Context, calls []LocalCall) (refs, edges []int64, err error) {
	const chunk = 2000
	for len(calls) > 0 {
		n := min(chunk, len(calls))
		pairs := make([][2]int64, n)
		for i, c := range calls[:n] {
			pairs[i] = [2]int64{c.RefID, int64(c.DefLine)}
		}
		calls = calls[n:]
		in, err := json.Marshal(pairs)
		if err != nil {
			return nil, nil, err
		}
		found, err := r.ids(ctx, `
			SELECT r.id
			  FROM json_each(?) c
			 CROSS JOIN symbol_references r ON r.id = json_extract(c.value, '$[0]')
			 CROSS JOIN symbols d ON d.id = r.resolved_symbol_id
			 WHERE r.resolution = 'resolved' AND r.resolution_source <> 'compiler'
			   AND NOT (d.file_id = r.file_id
			            AND json_extract(c.value, '$[1]') BETWEEN d.start_line AND d.end_line)
			   AND NOT EXISTS (SELECT 1 FROM file_imports i
			                    WHERE i.file_id = r.file_id AND i.start_line = json_extract(c.value, '$[1]'))
			 ORDER BY r.id`, string(in))
		if err != nil {
			return nil, nil, fmt.Errorf("registry: calls of local values: %w", err)
		}
		if len(found) == 0 {
			continue
		}
		in, err = json.Marshal(found)
		if err != nil {
			return nil, nil, err
		}
		gone, err := r.ids(ctx, `
			SELECT DISTINCT e.id
			  FROM json_each(?1) c
			 CROSS JOIN symbol_references r ON r.id = c.value
			 CROSS JOIN edges e INDEXED BY idx_edges_evidence
			         ON e.evidence_file_id = r.file_id AND e.evidence_line = r.start_line
			 WHERE e.index_run_id = r.index_run_id AND e.source_id <> 1 AND e.dst_id = r.resolved_symbol_id
			   AND e.kind_id IN (SELECT id FROM edge_kinds WHERE name IN ('CALLS','INSTANTIATES'))
			   AND NOT EXISTS (
			       SELECT 1 FROM symbol_references o
			        WHERE o.file_id = r.file_id AND o.start_line = r.start_line AND o.id <> r.id
			          AND o.index_run_id = r.index_run_id AND o.resolved_symbol_id = r.resolved_symbol_id
			          AND o.id NOT IN (SELECT value FROM json_each(?1)))
			 ORDER BY e.id`, string(in))
		if err != nil {
			return nil, nil, fmt.Errorf("registry: edges of calls of local values: %w", err)
		}
		refs, edges = append(refs, found...), append(edges, gone...)
	}
	return refs, edges, nil
}

// ids runs a query that returns one integer column.
func (r *Registry) ids(ctx context.Context, query string, args ...any) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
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
