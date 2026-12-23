package registry

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// UIRouteEndpoint is one client-side page route (an endpoint named
// "PAGE ..."), with the handler its declaration wrote and whether a handler
// is already bound to it.
type UIRouteEndpoint struct {
	EndpointRow
	Bound bool
}

// UIRouteEndpoints returns the run's client-side page routes.
func (r *Registry) UIRouteEndpoints(ctx context.Context, runID int64) ([]UIRouteEndpoint, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.name, s.fqn, f.path, s.start_line,
		       COALESCE(s.signature, ''), s.confidence,
		       EXISTS (SELECT 1 FROM edges_v x WHERE x.src_id = s.id AND x.kind = ? AND COALESCE(x.detail, '') <> ?)
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind = ? AND s.name LIKE 'PAGE %'
		 ORDER BY f.path, s.start_line, s.id`,
		string(model.EdgeExposes), UILayoutDetail, runID, string(model.KindEndpoint))
	if err != nil {
		return nil, fmt.Errorf("registry: ui route endpoints: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []UIRouteEndpoint
	for rows.Next() {
		var e UIRouteEndpoint
		if err := rows.Scan(&e.ID, &e.Name, &e.FQN, &e.Path, &e.Line, &e.Handler, &e.Confidence, &e.Bound); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// UILayoutDetail is the evidence detail of the EXPOSES edge from a page route
// to a layout that wraps it. EndpointReport folds such edges into the route's
// Middleware list, with the layout's file, instead of listing the route twice.
const UILayoutDetail = "layout"

// FileSymbolIDs returns, for each path the run holds, the id of its file
// symbol (the top level of the file).
func (r *Registry) FileSymbolIDs(ctx context.Context, runID int64, paths []string) (map[string]int64, error) {
	out := make(map[string]int64, len(paths))
	for start := 0; start < len(paths); start += idChunk {
		chunk := paths[start:min(start+idChunk, len(paths))]
		args := append([]any{runID}, toAny(chunk)...)
		rows, err := r.db.QueryContext(ctx, `
			SELECT f.path, s.id
			  FROM files f JOIN symbols s ON s.file_id = f.id AND s.kind = 'file'
			 WHERE f.index_run_id = ? AND f.path IN (`+strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")+`)`, args...)
		if err != nil {
			return nil, fmt.Errorf("registry: file symbols: %w", err)
		}
		for rows.Next() {
			var p string
			var id int64
			if err := rows.Scan(&p, &id); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[p] = id
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}
