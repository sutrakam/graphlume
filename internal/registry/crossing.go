package registry

import (
	"context"
	"fmt"
)

// DefinitionCounts returns, for each name, how many definitions of it the run
// holds in files of the given language.
func (r *Registry) DefinitionCounts(ctx context.Context, runID int64, language string, names []string) (map[string]int, error) {
	out := make(map[string]int, len(names))
	const chunkSize = 500
	for start := 0; start < len(names); start += chunkSize {
		chunk := names[start:min(start+chunkSize, len(names))]
		args := []any{runID, language}
		for _, n := range chunk {
			args = append(args, n)
		}
		rows, err := r.db.QueryContext(ctx, `
			SELECT s.name, count(*) FROM symbols s JOIN files f ON f.id = s.file_id
			 WHERE s.index_run_id = ? AND f.language = ? AND s.name IN (`+placeholders(len(chunk))+`)
			 GROUP BY s.name`, args...)
		if err != nil {
			return nil, fmt.Errorf("registry: definition counts: %w", err)
		}
		for rows.Next() {
			var n string
			var c int
			if err := rows.Scan(&n, &c); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[n] = c
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
