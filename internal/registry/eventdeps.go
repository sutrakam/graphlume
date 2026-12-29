package registry

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// eventEdgeFilesSQL reads the edges at the topics of n files: the topics first, then each end of their edges by its own index:
// "dst = topic OR src = topic" in one join read every edge of the run
// (19 s of CPU per update on one of 1.3 million).
func eventEdgeFilesSQL(n int) string {
	return `WITH ev(id) AS MATERIALIZED (
		        SELECT s.id FROM files f CROSS JOIN symbols s ON s.file_id = f.id
		         WHERE s.index_run_id = ?1 AND s.kind = ?2
		           AND f.index_run_id = ?1
		           AND f.path IN (` + strings.TrimSuffix(strings.Repeat("?,", n), ",") + `))
		      SELECT e.evidence_file FROM ev CROSS JOIN edges_v e ON e.dst_id = ev.id WHERE e.index_run_id = ?1
		       UNION
		      SELECT e.evidence_file FROM ev CROSS JOIN edges_v e ON e.src_id = ev.id WHERE e.index_run_id = ?1`
}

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
		q := eventEdgeFilesSQL(len(part))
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
