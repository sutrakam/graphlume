package registry

import (
	"context"
	"fmt"

	"github.com/sutrakam/graphlume/pkg/model"
)

// PHPMountFiles returns the indexed files that may mount PHP routes under a
// prefix: Laravel files that name base_path() or withRouting(), and YAML
// files that import a resource with a prefix (Symfony). The caller filters by
// path and parses each one.
func (r *Registry) PHPMountFiles(ctx context.Context, runID int64) ([]FileText, error) {
	// A long file stored as several files_fts rows is judged whole for the
	// words that must all appear (chunkedFilesHolding), and every file is
	// read once however many of its rows match.
	whole, err := r.chunkedFilesHoldingJSON(ctx, runID, [][]string{{"base path"}, {"withRouting"}, {"Route", "DIR"}, {"resource", "prefix"}})
	if err != nil {
		return nil, fmt.Errorf("registry: php mount files: %w", err)
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT f.path, gl_file_blob(fb.zstd, fb.raw_len)
		  FROM files f
		  JOIN file_blobs fb ON fb.file_id = f.id
		 WHERE (f.id IN (`+ftsMatchedFiles+`) OR f.id IN (SELECT value FROM json_each(?)))
		   AND f.index_run_id = ?
		   AND (f.path LIKE '%.php' OR f.path LIKE '%.yaml' OR f.path LIKE '%.yml')
		 ORDER BY f.path`,
		`content : "base path" OR content : "withRouting" OR (content : "Route" AND content : "DIR") OR (content : "resource" AND content : "prefix")`, whole, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: php mount files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []FileText
	for rows.Next() {
		var ft FileText
		if err := rows.Scan(&ft.Path, &ft.Content); err != nil {
			return nil, err
		}
		out = append(out, ft)
	}
	return out, rows.Err()
}

// PHPEndpoints returns every endpoint the run's PHP files declare.
func (r *Registry) PHPEndpoints(ctx context.Context, runID int64) ([]EndpointRow, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.name, s.fqn, f.path, s.start_line, COALESCE(s.doc, ''), COALESCE(s.confidence, '')
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind = ? AND s.kind IN ('endpoint', 'event', 'table', 'package') AND f.path LIKE '%.php'
		 ORDER BY f.path, s.start_line, s.id`,
		runID, string(model.KindEndpoint))
	if err != nil {
		return nil, fmt.Errorf("registry: php endpoints: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []EndpointRow
	for rows.Next() {
		var e EndpointRow
		if err := rows.Scan(&e.ID, &e.Name, &e.FQN, &e.Path, &e.Line, &e.Doc, &e.Confidence); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
