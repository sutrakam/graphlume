package mcp

import (
	"context"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// maxGuardRoutes bounds how many routes of one context answer list their
// guards, and maxGuardsPerRoute how many guards each lists.
const (
	maxGuardRoutes    = 3
	maxGuardsPerRoute = 12
)

// withGuardItems puts, right after a route of the pack or a handler of one,
// what runs before that route's handler: the middleware, guards, filters,
// hooks and interceptors the route guard pass linked to it, in the order
// they run. They are declared away from the route (a controller's
// before_action, an app.use above the mount, a group's
// RequireAuthorization), so neither the route's line nor the handler's body
// shows them.
func (s *Server) withGuardItems(ctx context.Context, runID int64, items []Item, floor model.Confidence) []Item {
	var eps []registry.Endpoint
	loaded := false
	out := make([]Item, 0, len(items))
	routes := 0
	seen := map[int64]bool{}
	for _, it := range items {
		out = append(out, it)
		if routes == maxGuardRoutes {
			continue
		}
		kind := model.EntityKind(it.Kind)
		if kind != model.KindEndpoint && kind != model.KindFunction && kind != model.KindMethod {
			continue
		}
		if !loaded {
			loaded = true
			var err error
			if eps, err = s.endpointReport(ctx, runID); err != nil {
				return items
			}
		}
		for _, e := range eps {
			if len(e.Guards) == 0 || seen[e.SymbolID] {
				continue
			}
			isRoute := kind == model.KindEndpoint && e.FilePath == it.Path && e.Line == it.Line
			isHandler := kind != model.KindEndpoint && e.HandlerPath == it.Path && e.Handler == it.Name
			if !isRoute && !isHandler {
				continue
			}
			seen[e.SymbolID] = true
			routes++
			for i, g := range guardItems(e) {
				if i == maxGuardsPerRoute {
					break
				}
				if !model.Confidence(g.Confidence).AtLeast(floor) {
					continue
				}
				out = append(out, g)
			}
			if routes == maxGuardRoutes {
				break
			}
		}
	}
	return out
}
