package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// guardedRoute is a route whose handler is in a controller and whose guards
// the route guard pass found away from the route: a group's Use and a
// controller filter.
func guardedRoute(b *indexBuilder) {
	b.file("routes.go", "go", 20, typ("GET /me", model.KindEndpoint, 8, 8))
	b.file("users.go", "go", 40, fn("Me", 5, 10), fn("Auth", 20, 25))
	b.edge(symKey("routes.go", "GET /me", 8), symKey("users.go", "Me", 5), model.EdgeExposes, model.ConfidenceHigh, "routes.go", 8)
	b.wellBound("go", ".go")
}

func seedGuards(ctx context.Context, reg *registry.Registry, runID int64) {
	b := &indexBuilder{}
	guardedRoute(b)
	b.seed(ctx, reg, runID)
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		panic(err)
	}
	id := map[string]int64{}
	for _, s := range syms {
		id[s.Name] = s.ID
	}
	if _, err := reg.ReplaceRouteGuards(ctx, runID, []registry.RouteGuard{
		{EndpointID: id["GET /me"], Ord: 0, Scope: registry.GuardScopeGroup, Name: "Auth", Written: "v1.Use(Auth)",
			FilePath: "routes.go", Line: 6, Confidence: model.ConfidenceHigh, GuardID: id["Auth"]},
		{EndpointID: id["GET /me"], Ord: 1, Scope: registry.GuardScopeRoute, Name: "RateLimit", Written: "r.With(RateLimit)",
			FilePath: "routes.go", Line: 8, Confidence: model.ConfidenceMedium},
	}); err != nil {
		panic(err)
	}
}

// The endpoints answer names a route's guards in the order they run, and
// lists each with its declaration and place when few routes match.
func TestEndpointsAnswerStatesRouteGuards(t *testing.T) {
	fs := newFullServer(t, seedGuards)
	text, _ := answer(t, fs.sess, "endpoints", map[string]any{"query": "/me"})
	for _, want := range []string{
		"guards, in order: Auth, RateLimit",
		"guard Auth  routes.go:6",
		"runs before GET /me (group, #1 in order): v1.Use(Auth)",
		"runs before GET /me (route, #2 in order): r.With(RateLimit)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("endpoints answer lacks %q:\n%s", want, text)
		}
	}
}

// A context pack that holds a route's handler puts the route's guards right
// after it: they are declared away from both the route and the handler.
func TestContextPackListsTheGuardsOfItsRoutes(t *testing.T) {
	fs := newFullServer(t, seedGuards)
	text, _ := answer(t, fs.sess, "context", map[string]any{"task": "change what GET /me returns in Me"})
	if !strings.Contains(text, "runs before GET /me (group, #1 in order): v1.Use(Auth)") {
		t.Errorf("context answer lacks the route's guard:\n%s", text)
	}
	// A floor above medium leaves the medium guard out.
	text, _ = answer(t, fs.sess, "context", map[string]any{"task": "change what GET /me returns in Me", "min_confidence": "high"})
	if strings.Contains(text, "RateLimit") {
		t.Errorf("a medium guard passed a high floor:\n%s", text)
	}
}
