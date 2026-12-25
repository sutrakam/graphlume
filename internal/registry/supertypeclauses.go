package registry

import (
	"context"
	"fmt"

	"github.com/sutrakam/graphlume/pkg/model"
)

// ClauseAt is where a supertype is written in a file: the start of its simple
// name, as the parser recorded it.
type ClauseAt struct{ Line, Col int }

// SupertypeClauses is every supertype the parser read in a declaration's own
// header in one file, by position, with the relation its clause states:
// EXTENDS for `extends B` and IMPLEMENTS for `implements B`. A supertype
// recorded for a type written elsewhere (Rust's `impl Trait for Type`) is left
// out, because what encloses the line is not what the clause belongs to.
func (r *Registry) SupertypeClauses(ctx context.Context, fileID int64) (map[ClauseAt]model.EdgeKind, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT start_line, start_col, kind FROM symbol_references
		 WHERE file_id = ? AND start_line > 0 AND receiver_kind <> ?
		   AND (kind LIKE 'reference.extends%' OR kind LIKE 'reference.implementation%')`,
		fileID, model.ReceiverImplementer)
	if err != nil {
		return nil, fmt.Errorf("registry: supertype clauses of file %d: %w", fileID, err)
	}
	defer rows.Close()
	out := map[ClauseAt]model.EdgeKind{}
	for rows.Next() {
		var at ClauseAt
		var kind string
		if err := rows.Scan(&at.Line, &at.Col, &kind); err != nil {
			return nil, fmt.Errorf("registry: supertype clauses of file %d: scan: %w", fileID, err)
		}
		out[at] = model.EdgeImplements
		if kind == "reference.extends" {
			out[at] = model.EdgeExtends
		}
	}
	return out, rows.Err()
}
