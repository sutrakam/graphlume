package registry

import (
	"context"
	"fmt"

	"github.com/sutrakam/graphlume/pkg/model"
)

// EndpointsIn returns every endpoint the run's files with an extension declare.
func (r *Registry) EndpointsIn(ctx context.Context, runID int64, ext string) ([]EndpointRow, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.name, s.fqn, f.path, s.start_line, COALESCE(s.doc, ''), COALESCE(s.confidence, '')
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind = ? AND s.kind IN ('endpoint', 'event', 'table', 'package')
		   AND f.path LIKE '%' || ?
		 ORDER BY f.path, s.start_line, s.id`,
		runID, string(model.KindEndpoint), ext)
	if err != nil {
		return nil, fmt.Errorf("registry: endpoints in %s: %w", ext, err)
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

// FilesMatchingIn returns the run's files with an extension whose text matches
// a full-text query, with their text.
func (r *Registry) FilesMatchingIn(ctx context.Context, runID int64, ext, query string) ([]FileText, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT f.path, gl_file_blob(fb.zstd, fb.raw_len)
		  FROM files f
		  JOIN file_blobs fb ON fb.file_id = f.id
		 WHERE f.id IN (`+ftsMatchedFiles+`)
		   AND f.index_run_id = ?
		   AND f.path LIKE '%' || ?
		 ORDER BY f.path`, query, runID, ext)
	if err != nil {
		return nil, fmt.Errorf("registry: files matching in %s: %w", ext, err)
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

// CountUnreadRoutes is how many endpoints of the run show, in the route their
// own file declares, a part that was not read: mark, or a name kept as it is written.
func (r *Registry) CountUnreadRoutes(ctx context.Context, runID int64, mark string) (int, error) {
	var n int
	err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM symbols
		 WHERE index_run_id = ? AND kind = ? AND kind IN ('endpoint', 'event', 'table', 'package')
		   AND (instr(fqn, ?) > 0 OR instr(fqn, '${') > 0 OR fqn GLOB '*{[A-Z]*' OR fqn GLOB '*{[a-z_]*.[A-Za-z]*}*')`,
		runID, string(model.KindEndpoint), mark).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("registry: unread routes: %w", err)
	}
	return n, nil
}
