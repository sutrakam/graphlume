package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

func seedArticleRoutes(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	fileID, _ := w.AddFile(ctx, &model.File{Path: "routes/api.go", Language: "go", ContentHash: "r1", ParseStatus: "ok"})
	for i, sig := range []string{"GET /articles/:slug", "POST /articles", "DELETE /articles/{slug}/comments/{id}"} {
		_, _ = w.AddSymbol(ctx, &model.Symbol{
			FileID: fileID, Kind: model.KindEndpoint, Name: sig, FQN: "endpoint:" + sig,
			Range:    model.Range{Start: model.Position{Line: 10 + i}, End: model.Position{Line: 10 + i}},
			Exported: true, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		})
	}
	_ = w.Flush(ctx)
	_ = w.Close()
}

// TestContextOnARouteNoEndpointServesLeadsUnknown: the backend audit's g
// questions asked context about a route that does not exist and got its
// neighbours under a strong verdict. The first line now says the route is not
// indexed and names the nearest ones.
func TestContextOnARouteNoEndpointServesLeadsUnknown(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedArticleRoutes)
	text, res := answer(t, sess, "context", map[string]any{"task": "What handles PUT /articles/:slug/archive ?"})
	if res.IsError {
		t.Fatalf("context failed:\n%s", text)
	}
	first := firstLine(text)
	if !strings.HasPrefix(first, leadUnknown) || !strings.Contains(first, "No endpoint PUT /articles/:slug/archive is indexed") ||
		!strings.Contains(first, "GET /articles/:slug") {
		t.Errorf("first line does not state the route is absent: %q", first)
	}
	if strings.Contains(text, "verdict: strong") {
		t.Errorf("an answer about an absent route graded strong:\n%s", text)
	}

	// A route that exists, spelled with another parameter syntax and an
	// application prefix the index did not compose, is not called absent.
	for _, task := range []string{"What handles GET /api/articles/{slug}?", "fix DELETE /articles/:a/comments/:b", "change the /articles endpoint"} {
		text, _ = answer(t, sess, "context", map[string]any{"task": task})
		if strings.Contains(text, "No endpoint") {
			t.Errorf("task %q: a served route reported absent:\n%s", task, firstLine(text))
		}
	}
}

// TestAParameterRouteDoesNotServeEveryTail: GET /articles/{slug} does not
// serve /api/articles/{slug}/history (the audit's actix negative), and a route
// starting with a parameter does not match the tail of any path.
func TestAParameterRouteDoesNotServeEveryTail(t *testing.T) {
	want := taskRoute{method: "GET", path: "/api/articles/{article_title_slug}/history"}
	for _, sig := range []string{"GET /articles/{slug}", "GET /{tail}", "GET /api/articles/{slug}/comments"} {
		if endpointMatches(want, registry.Endpoint{Signature: sig}) {
			t.Errorf("%s matched %s", sig, want.path)
		}
	}
	for _, sig := range []string{"GET /articles/:slug/history", "ANY /api/articles/{s}/history"} {
		if !endpointMatches(want, registry.Endpoint{Signature: sig}) {
			t.Errorf("%s did not match %s", sig, want.path)
		}
	}
	if !endpointMatches(taskRoute{method: "GET", path: "/tags"}, registry.Endpoint{Signature: "GET /api/tags"}) {
		t.Error("a task leaving out the composed prefix did not match")
	}
	if r, _ := routeInTask("Which function handles GET /status?"); r.path != "/status" {
		t.Errorf("trailing punctuation kept: %q", r.path)
	}
	if !endpointMatches(taskRoute{method: "GET", path: "/articles/42"}, registry.Endpoint{Signature: "GET /articles/{id}"}) {
		t.Error("a concrete value did not match a route parameter")
	}
}

func TestRouteInTaskIgnoresFilePaths(t *testing.T) {
	if r, ok := routeInTask("change the path /etc/config.yaml handling"); ok {
		t.Errorf("file path read as a route: %+v", r)
	}
	if r, ok := routeInTask("POST /v1/users/{id}"); !ok || r.method != "POST" || r.path != "/v1/users/{id}" {
		t.Errorf("method route not read: %+v %v", r, ok)
	}
}
