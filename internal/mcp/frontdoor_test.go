package mcp

import (
	"context"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestFrontdoorCompactProfile(t *testing.T) {
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	tools := fs.srv.Tools()
	if len(tools) != 1 || tools[0] != "graphlume" {
		t.Fatalf("expected only ['graphlume'], got %v", tools)
	}

	ctx := context.Background()

	// 1. Overview action
	res, err := fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graphlume",
		Arguments: map[string]any{
			"action": "overview",
		},
	})
	if err != nil {
		t.Fatalf("call overview: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("empty response from overview")
	}

	// 2. Search action
	res, err = fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graphlume",
		Arguments: map[string]any{
			"action": "search",
			"query":  "entry",
		},
	})
	if err != nil {
		t.Fatalf("call search: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("empty response from search")
	}

	// 3. Diff action
	res, err = fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graphlume",
		Arguments: map[string]any{
			"action": "diff",
			"diff":   "diff --git a/foo.go b/foo.go\n--- a/foo.go\n+++ b/foo.go\n@@ -1,2 +1,2 @@\n-old\n+new",
		},
	})
	if err != nil {
		t.Fatalf("call diff: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("empty response from diff")
	}

	// 4. Query action
	res, err = fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graphlume",
		Arguments: map[string]any{
			"action": "query",
			"query":  "SELECT count(*) as total_symbols FROM symbols",
		},
	})
	if err != nil {
		t.Fatalf("call query: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("empty response from query")
	}
	qText := res.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(qText, "total_symbols") {
		t.Errorf("expected table with total_symbols, got: %s", qText)
	}

	// 5. Blindspots action
	_, err = fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graphlume",
		Arguments: map[string]any{
			"action": "blindspots",
		},
	})
	if err != nil {
		t.Fatalf("call blindspots: %v", err)
	}

	// 6. Projects action
	res, err = fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graphlume",
		Arguments: map[string]any{
			"action": "projects",
		},
	})
	if err != nil {
		t.Fatalf("call projects: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("empty response from projects action")
	}

	// 7. Invalid action gives friendly error
	res, err = fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graphlume",
		Arguments: map[string]any{
			"action": "fly_to_moon",
		},
	})
	if err != nil {
		t.Fatalf("call invalid action: %v", err)
	}
	text := res.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(text, "fly_to_moon") || !strings.Contains(text, "endpoints") || !strings.Contains(text, "blindspots") {
		t.Errorf("expected helpful error for invalid action, got: %s", text)
	}

	// 8. Empty action names all supported action families including estate
	res, err = fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name:      "graphlume",
		Arguments: map[string]any{"action": ""},
	})
	if err != nil {
		t.Fatalf("call empty action: %v", err)
	}
	emptyText := res.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(emptyText, "estate") || !strings.Contains(emptyText, "paths") {
		t.Errorf("empty action error missing actions: %s", emptyText)
	}

	// 9. Parameter forwarding checks (endpoints, tables, config, blindspots, rename, context, tests)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"context", map[string]any{"action": "context", "query": "entry", "max_tokens": 2000, "hub_degree_limit": 25, "limit": 5}},
		{"tests", map[string]any{"action": "tests", "name": "entry", "max_depth": 2, "hub_degree_limit": 25}},
		{"impact", map[string]any{"action": "impact", "name": "entry", "hub_degree_limit": 25}},
		{"endpoints", map[string]any{"action": "endpoints", "kind": "GET", "query": "/health", "within": "src/"}},
		{"tables", map[string]any{"action": "tables", "query": "orders", "within": "src/"}},
		{"config", map[string]any{"action": "config", "query": "PORT", "status": "undeclared", "limit": 10}},
		{"blindspots", map[string]any{"action": "blindspots", "kind": "unresolved_call", "limit": 10}},
		{"rename", map[string]any{"action": "rename", "name": "entry", "new_name": "startEntry"}},
	} {
		r, callErr := fs.sess.CallTool(ctx, &sdk.CallToolParams{
			Name:      "graphlume",
			Arguments: tc.args,
		})
		if callErr != nil {
			t.Fatalf("%s: %v", tc.name, callErr)
		}
		if len(r.Content) == 0 {
			t.Fatalf("%s: empty content", tc.name)
		}
	}
}
