package registry

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// EventEdgeFiles lists the files, other than the given ones, whose edges
// start or end at an event topic node held by one of the given files.
//
// UnifyEventSymbols keeps one node per topic, the first file's by path, and
// points every file's publish and consume edges at it. Replacing or deleting
// that file deletes the node, and the edges of the other files go with it:
// an incremental index has to read those files again, which writes their
// edges back, or the topic loses its other producers and consumers that an
// index of the same tree from scratch keeps.
func (r *Registry) EventEdgeFiles(ctx context.Context, runID int64, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	given := make(map[string]bool, len(paths))
	for _, p := range paths {
		given[p] = true
	}
	found := map[string]bool{}
	const chunk = 500
	for start := 0; start < len(paths); start += chunk {
		part := paths[start:min(start+chunk, len(paths))]
		args := make([]any, 0, len(part)+2)
		args = append(args, runID, string(model.KindEvent))
		for _, p := range part {
			args = append(args, p)
		}
		q := `SELECT DISTINCT e.evidence_file
		        FROM symbols ev
		        JOIN files f ON f.id = ev.file_id
		        JOIN edges_v e ON e.index_run_id = ev.index_run_id AND (e.dst_id = ev.id OR e.src_id = ev.id)
		       WHERE ev.index_run_id = ? AND ev.kind = ?
		         AND f.path IN (` + strings.TrimSuffix(strings.Repeat("?,", len(part)), ",") + `)`
		rows, err := r.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("registry: event edge files: %w", err)
		}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("registry: event edge files: %w", err)
			}
			if p != "" && !given[p] {
				found[p] = true
			}
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, fmt.Errorf("registry: event edge files: %w", err)
		}
	}
	out := make([]string, 0, len(found))
	for p := range found {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}
