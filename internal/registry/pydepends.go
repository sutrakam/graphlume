package registry

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// DependencyDetail begins the detail of every edge the FastAPI dependency
// pass writes (pipeline.LinkPythonDependencies). On an EXPOSES edge it marks
// a dependency that runs before the route's handler, as "middleware" does.
const DependencyDetail = "FastAPI dependency"

// isGuardDetail reports whether an EXPOSES edge's detail says its target runs
// before the route's handler and is not the handler.
func isGuardDetail(detail string) bool {
	return detail == "middleware" || detail == UILayoutDetail || strings.HasPrefix(detail, GuardDetail) || strings.HasPrefix(detail, DependencyDetail)
}

// PyDefinition is one definition of a file: a function, method, class or
// module-level name.
type PyDefinition struct {
	ID int64
	// Name is the definition's name below the file: `get_db`, `Auth.__call__`.
	Name      string
	Kind      model.EntityKind
	StartLine int
}

// PythonFileDefinitions returns the functions, methods, classes, constants and
// variables one file defines, keyed by their name below the file. Two
// definitions of one name keep the first.
func (r *Registry) PythonFileDefinitions(ctx context.Context, runID int64, path string) (map[string]PyDefinition, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.fqn, s.kind, s.start_line
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE f.index_run_id = ? AND f.path = ? AND s.index_run_id = ?
		   AND s.kind IN (?, ?, ?, ?, ?)
		 ORDER BY s.start_line, s.id`,
		runID, path, runID, string(model.KindFunction), string(model.KindMethod), string(model.KindClass),
		string(model.KindConstant), string(model.KindVariable))
	if err != nil {
		return nil, fmt.Errorf("registry: definitions of %s: %w", path, err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]PyDefinition{}
	for rows.Next() {
		var d PyDefinition
		var fqn, kind string
		if err := rows.Scan(&d.ID, &fqn, &kind, &d.StartLine); err != nil {
			return nil, err
		}
		name, ok := strings.CutPrefix(fqn, path+":")
		if !ok {
			continue
		}
		d.Name, d.Kind = name, model.EntityKind(kind)
		if _, dup := out[name]; !dup {
			out[name] = d
		}
	}
	return out, rows.Err()
}

// ReplaceDependencyEdges makes edges the run's whole set of FastAPI
// dependency edges: those the pass wrote before are deleted and these are
// written, in one transaction. A dependency removed from a router in one file
// stops being linked to the routes another file declares, which no
// re-indexing of the routes' own file would do. Returns how many edges the
// run holds afterwards that it did not hold before, less those that went.
func (r *Registry) ReplaceDependencyEdges(ctx context.Context, runID int64, edges []model.Edge) (int, error) {
	for i := range edges {
		if !strings.HasPrefix(edges[i].Evidence.Detail, DependencyDetail) {
			return 0, fmt.Errorf("registry: dependency edge without the %q detail: %q", DependencyDetail, edges[i].Evidence.Detail)
		}
		if edges[i].Confidence == model.ConfidenceExact {
			return 0, fmt.Errorf("registry: a dependency edge is read from source text and is never exact")
		}
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: replace dependency edges: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE index_run_id = ? AND detail LIKE ?`,
		runID, DependencyDetail+"%")
	if err != nil {
		return 0, fmt.Errorf("registry: replace dependency edges: delete: %w", err)
	}
	gone, _ := res.RowsAffected()
	n, err := addResolvedEdgesTx(ctx, tx, runID, edges)
	if err != nil {
		return 0, err
	}
	return n - int(gone), tx.Commit()
}

// RunsWith is something the framework runs on a definition's behalf, or the
// class an instance is called through.
type RunsWith struct {
	Name, Kind, FilePath string
	StartLine            int
	Confidence, Source   string
	// Detail is the edge's own account of the link.
	Detail string
	// Route is the endpoint the link was read through, "" for a direct one.
	Route string
	// Instance marks the class a module-level name is an instance of, and
	// Call that class's own __call__.
	Instance, Call bool
}

// RunsWith lists what runs for a definition without the definition calling
// it: the dependencies its parameters ask for, the dependencies declared on
// the routes it handles, and, for a module-level name bound to an instance,
// the class and the __call__ a call through the name reaches. Rows below
// floor are left out; at most limit are returned.
func (r *Registry) RunsWith(ctx context.Context, runID, symbolID int64, floor model.Confidence, limit int) ([]RunsWith, error) {
	if limit <= 0 {
		limit = 8
	}
	rank := floor.Rank()
	conf := fmt.Sprintf(confidenceRankCase, "e.confidence")
	q := `
		SELECT d.name, d.kind, f.path, d.start_line, e.confidence, e.source, COALESCE(e.detail, ''), '', 0, 0
		  FROM edges_v e
		  JOIN symbols d ON d.id = e.dst_id
		  JOIN files f ON f.id = d.file_id
		 WHERE e.index_run_id = ?1 AND e.src_id = ?2 AND e.detail LIKE ?3 AND ` + conf + ` >= ?4
		UNION ALL
		SELECT d.name, d.kind, f.path, d.start_line, e.confidence, e.source, COALESCE(e.detail, ''), ep.name, 0, 0
		  FROM edges_v h
		  JOIN symbols ep ON ep.id = h.src_id AND ep.kind = ?5
		  JOIN edges_v e ON e.src_id = ep.id AND e.kind = ?6 AND e.index_run_id = ?1
		                AND (e.detail LIKE ?3 OR e.detail LIKE 'middleware%')
		  JOIN symbols d ON d.id = e.dst_id
		  JOIN files f ON f.id = d.file_id
		 WHERE h.index_run_id = ?1 AND h.dst_id = ?2 AND h.kind = ?6
		   AND COALESCE(h.detail, '') NOT LIKE ?3 AND COALESCE(h.detail, '') NOT LIKE 'middleware%'
		   AND d.id <> ?2 AND ` + conf + ` >= ?4
		UNION ALL
		SELECT d.name, d.kind, f.path, d.start_line, e.confidence, e.source, COALESCE(e.detail, ''), '', 1, 0
		  FROM edges_v e
		  JOIN symbols me ON me.id = e.src_id AND me.kind IN (?7, ?8)
		  JOIN symbols d ON d.id = e.dst_id
		  JOIN files f ON f.id = d.file_id
		 WHERE e.index_run_id = ?1 AND e.src_id = ?2 AND e.kind = ?9 AND ` + conf + ` >= ?4
		UNION ALL
		SELECT c.name, c.kind, f.path, c.start_line, e.confidence, e.source, COALESCE(e.detail, ''), d.name, 1, 1
		  FROM edges_v e
		  JOIN symbols me ON me.id = e.src_id AND me.kind IN (?7, ?8)
		  JOIN symbols d ON d.id = e.dst_id
		  JOIN symbols c ON c.index_run_id = ?1 AND c.fqn = d.fqn || '.__call__'
		  JOIN files f ON f.id = c.file_id
		 WHERE e.index_run_id = ?1 AND e.src_id = ?2 AND e.kind = ?9 AND ` + conf + ` >= ?4
		 LIMIT ?10`
	rows, err := r.db.QueryContext(ctx, q, runID, symbolID, DependencyDetail+"%", rank,
		string(model.KindEndpoint), string(model.EdgeExposes),
		string(model.KindConstant), string(model.KindVariable), string(model.EdgeInstantiates), limit*4)
	if err != nil {
		return nil, fmt.Errorf("registry: what runs with %d: %w", symbolID, err)
	}
	defer func() { _ = rows.Close() }()
	var out []RunsWith
	seen := map[string]bool{}
	for rows.Next() {
		var w RunsWith
		if err := rows.Scan(&w.Name, &w.Kind, &w.FilePath, &w.StartLine, &w.Confidence, &w.Source, &w.Detail,
			&w.Route, &w.Instance, &w.Call); err != nil {
			return nil, err
		}
		// One dependency declared for three routes of a handler is one row.
		key := fmt.Sprintf("%s:%d:%t:%t", w.FilePath, w.StartLine, w.Instance, w.Call)
		if seen[key] || len(out) >= limit {
			continue
		}
		seen[key] = true
		out = append(out, w)
	}
	return out, rows.Err()
}
