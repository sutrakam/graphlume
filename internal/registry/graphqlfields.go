package registry

import (
	"context"
	"fmt"
)

// FieldResolver is a GraphQL schema field and a method of the same name: the
// candidate resolver, joined by Type.field in the pass that reads these.
type FieldResolver struct {
	FieldID, ResolverID   int64
	FieldFQN, ResolverFQN string
	ResolverPath          string
	ResolverLine          int
}

// FieldResolvers lists each symbol whose doc marks it as a schema field (doc)
// with every method in the run that has its name.
func (r *Registry) FieldResolvers(ctx context.Context, runID int64, doc string) ([]FieldResolver, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT f.id, f.fqn, m.id, m.fqn, mf.path, m.start_line
		  FROM symbols f
		  JOIN symbols m ON m.index_run_id = f.index_run_id AND m.name = f.name AND m.kind = 'method'
		  JOIN files mf ON mf.id = m.file_id
		 WHERE f.index_run_id = ? AND f.kind = 'field' AND f.doc = ?
		 ORDER BY f.id, m.id`, runID, doc)
	if err != nil {
		return nil, fmt.Errorf("field resolvers: %w", err)
	}
	defer rows.Close()
	var out []FieldResolver
	for rows.Next() {
		var fr FieldResolver
		if err := rows.Scan(&fr.FieldID, &fr.FieldFQN, &fr.ResolverID, &fr.ResolverFQN, &fr.ResolverPath, &fr.ResolverLine); err != nil {
			return nil, err
		}
		out = append(out, fr)
	}
	return out, rows.Err()
}
