package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

func TestExploreTool(t *testing.T) {
	fs := newFullServer(t, seedChain, withProfile(config.MCPFull))
	ctx := context.Background()

	// 1. Explore via standalone explore tool
	res, err := fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "explore",
		Arguments: map[string]any{
			"name": "middle",
		},
	})
	if err != nil {
		t.Fatalf("call explore: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("empty response from explore")
	}
	tc, ok := res.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("expected TextContent, got %T", res.Content[0])
	}
	if !strings.Contains(tc.Text, "middle") {
		t.Errorf("expected text to mention 'middle', got: %s", tc.Text)
	}

	// 2. Explore via frontdoor action: explore
	fsFront := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	resFront, err := fsFront.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graphlume",
		Arguments: map[string]any{
			"action": "explore",
			"name":   "middle",
		},
	})
	if err != nil {
		t.Fatalf("call frontdoor explore: %v", err)
	}
	if len(resFront.Content) == 0 {
		t.Fatal("empty response from frontdoor explore")
	}
	tcFront, ok := resFront.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("expected TextContent, got %T", resFront.Content[0])
	}
	if !strings.Contains(tcFront.Text, "middle") {
		t.Errorf("expected frontdoor text to mention 'middle', got: %s", tcFront.Text)
	}
}

func TestExploreReportsSectionErrors(t *testing.T) {
	fs := newFullServer(t, seedChain, withProfile(config.MCPFull))
	fs.srv.exploreEdgePageHook = func(ctx context.Context, runID, symID int64, incoming bool, limit, offset int, filter registry.EdgeFilter) ([]registry.EdgeHit, int, error) {
		if incoming {
			return nil, 0, errors.New("injected callers error")
		}
		return fs.reg.EdgePage(ctx, runID, symID, incoming, limit, offset, filter)
	}

	_, res := answer(t, fs.sess, "explore", map[string]any{"name": "middle"})
	if res.IsError {
		t.Fatalf("unexpected error: %v", res)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var got Response
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got.Summary, "0 caller") {
		t.Errorf("Summary must not claim 0 callers on error: %q", got.Summary)
	}
	found := false
	for _, n := range got.Notes {
		if strings.Contains(n, "callers unavailable") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("Notes = %v, want note containing 'callers unavailable'", got.Notes)
	}
}
