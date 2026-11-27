package registry

import (
	"context"
	"fmt"
)

// UnboundCallsWithin counts, for each definition in ids, the calls written
// inside its lines that the index has not bound: the ambiguous ones (it found
// candidates in this repository and chose none) and the pending ones (not
// resolved yet). Definitions with none are absent from the map.
//
// An unresolved call is not counted. The resolver records 'unresolved' when a
// name matched no definition in the index, which is a call out of the
// repository (see ResolutionStats.Bindable); it can never be a call to another
// definition here. An ambiguous or pending call can, which is what a caller
// asking "is this definition provably separate from that one" needs to know.
//
// A definition's lines include those of anything nested in it, so a call in a
// closure counts for the function around it as well.
func (r *Registry) UnboundCallsWithin(ctx context.Context, runID int64, ids []int64) (map[int64]int, error) {
	out := make(map[int64]int, len(ids))
	const page = 500
	for start := 0; start < len(ids); start += page {
		chunk := ids[start:min(start+page, len(ids))]
		args := make([]any, 0, len(chunk)+2)
		args = append(args, runID, runID)
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := r.db.QueryContext(ctx, `
			SELECT s.id, COUNT(sr.id)
			  FROM symbols s
			  JOIN symbol_references sr ON sr.file_id = s.file_id
			 WHERE +s.index_run_id = ? AND sr.index_run_id = ?
			   AND s.id IN (`+placeholders(len(chunk))+`)
			   AND sr.kind LIKE '%call%'
			   AND sr.resolution IN ('ambiguous', 'pending')
			   AND sr.start_line BETWEEN s.start_line AND MAX(s.end_line, s.start_line)
			 GROUP BY s.id`, args...)
		if err != nil {
			return nil, fmt.Errorf("registry: unbound calls: %w", err)
		}
		for rows.Next() {
			var id int64
			var n int
			if err := rows.Scan(&id, &n); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("registry: unbound calls: scan: %w", err)
			}
			out[id] = n
		}
		err = rows.Err()
		if cerr := rows.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, fmt.Errorf("registry: unbound calls: %w", err)
		}
	}
	return out, nil
}
