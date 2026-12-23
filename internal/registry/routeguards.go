package registry

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// GuardDetail begins the detail of every EXPOSES edge the route guard pass
// (pipeline.LinkRouteGuards) writes from a route to a guard the repository
// defines. The parse-time edge of a middleware named on the route's own line
// has the detail "middleware" alone.
const GuardDetail = "middleware ("

// Guard scopes: where the declaration that attaches a guard to a route is.
const (
	GuardScopeRoute      = "route"
	GuardScopeController = "controller"
	GuardScopeGroup      = "group"
	GuardScopeGlobal     = "global"
	// GuardScopeServer is server-wide on one of several programs serving
	// the route; the guards of different servers are alternatives.
	GuardScopeServer = "server"
)

// RouteGuard is one guard that runs before a route's handler.
type RouteGuard struct {
	EndpointID int64
	// Ord is the guard's place in the order the framework runs them.
	Ord int
	// Scope is GuardScopeRoute, -Controller, -Group, -Global or -Server.
	Scope string
	// Name is what the declaration names (authenticate_user!, cors, IsAuthenticated);
	// Written the declaration as the source spells it.
	Name, Written string
	// FilePath and Line are where the declaration is.
	FilePath   string
	Line       int
	Confidence model.Confidence
	// GuardID is the definition that runs, 0 when the repository has none
	// (a guard from an installed package).
	GuardID int64
}

// String is the guard as an answer states it: the declaration, its scope and
// where it is.
func (g RouteGuard) String() string {
	w := g.Written
	if w == "" {
		w = g.Name
	}
	return fmt.Sprintf("%s (%s, %s:%d)", w, g.Scope, g.FilePath, g.Line)
}

// ReplaceRouteGuards makes guards the run's whole set of route guards and
// writes an EXPOSES edge from the route to each guard the repository defines,
// in one transaction: the rows and edges an earlier pass wrote are deleted
// first, so a guard removed from a controller stops being listed for its
// routes. Returns how many rows the run holds.
func (r *Registry) ReplaceRouteGuards(ctx context.Context, runID int64, guards []RouteGuard) (int, error) {
	var edges []model.Edge
	seen := map[[2]int64]bool{}
	for _, g := range guards {
		if g.Confidence == model.ConfidenceExact || g.Confidence == "" {
			return 0, fmt.Errorf("registry: route guard %q: confidence %q: a guard is read from source text and is never exact", g.Name, g.Confidence)
		}
		if g.GuardID == 0 || g.GuardID == g.EndpointID || seen[[2]int64{g.EndpointID, g.GuardID}] {
			continue
		}
		seen[[2]int64{g.EndpointID, g.GuardID}] = true
		edges = append(edges, model.Edge{
			SrcID: g.EndpointID, DstID: g.GuardID, Kind: model.EdgeExposes, Confidence: g.Confidence,
			Evidence: model.Evidence{
				FilePath: g.FilePath, Range: model.Range{Start: model.Position{Line: g.Line}},
				Source: model.SourceSourceCode, Detail: GuardDetail + g.Scope + "): " + clip(g.Written, 160),
			},
		})
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: replace route guards: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM route_guards WHERE index_run_id = ?`, runID); err != nil {
		return 0, fmt.Errorf("registry: replace route guards: delete: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE index_run_id = ? AND detail LIKE ?`,
		runID, GuardDetail+"%"); err != nil {
		return 0, fmt.Errorf("registry: replace route guard edges: delete: %w", err)
	}
	if len(guards) > 0 {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO route_guards
			(index_run_id, endpoint_id, ord, scope, name, written, file_path, line, confidence, guard_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, 0))`)
		if err != nil {
			return 0, fmt.Errorf("registry: replace route guards: prepare: %w", err)
		}
		defer func() { _ = stmt.Close() }()
		for _, g := range guards {
			if _, err := stmt.ExecContext(ctx, runID, g.EndpointID, g.Ord, g.Scope, g.Name, clip(g.Written, 200),
				g.FilePath, g.Line, string(g.Confidence), g.GuardID); err != nil {
				return 0, fmt.Errorf("registry: route guard %q: %w", g.Name, err)
			}
		}
	}
	if _, err := addResolvedEdgesTx(ctx, tx, runID, edges); err != nil {
		return 0, err
	}
	return len(guards), tx.Commit()
}

// RouteGuards returns the guards of the run's routes, by endpoint, in the
// order they run.
func (r *Registry) RouteGuards(ctx context.Context, runID int64) (map[int64][]RouteGuard, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT endpoint_id, ord, scope, name, written, file_path, line, confidence, COALESCE(guard_id, 0)
		  FROM route_guards
		 WHERE index_run_id = ?
		 ORDER BY endpoint_id, ord`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: route guards: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[int64][]RouteGuard{}
	for rows.Next() {
		var g RouteGuard
		var conf string
		if err := rows.Scan(&g.EndpointID, &g.Ord, &g.Scope, &g.Name, &g.Written, &g.FilePath, &g.Line, &conf, &g.GuardID); err != nil {
			return nil, err
		}
		g.Confidence = model.Confidence(conf)
		out[g.EndpointID] = append(out[g.EndpointID], g)
	}
	return out, rows.Err()
}

// GuardsOfEndpoint returns one route's guards, in the order they run.
func (r *Registry) GuardsOfEndpoint(ctx context.Context, endpointID int64) ([]RouteGuard, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT endpoint_id, ord, scope, name, written, file_path, line, confidence, COALESCE(guard_id, 0)
		  FROM route_guards
		 WHERE endpoint_id = ?
		 ORDER BY ord`, endpointID)
	if err != nil {
		return nil, fmt.Errorf("registry: guards of %d: %w", endpointID, err)
	}
	defer func() { _ = rows.Close() }()
	var out []RouteGuard
	for rows.Next() {
		var g RouteGuard
		var conf string
		if err := rows.Scan(&g.EndpointID, &g.Ord, &g.Scope, &g.Name, &g.Written, &g.FilePath, &g.Line, &conf, &g.GuardID); err != nil {
			return nil, err
		}
		g.Confidence = model.Confidence(conf)
		out = append(out, g)
	}
	return out, rows.Err()
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
