package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// A condition the caller can recover from by calling again, or after a step
// it is told, is an answer with guidance, not an error: an early isError
// teaches an agent to stop calling the tool.
func TestRecoverableConditionsNotIsError(t *testing.T) {
	// A cursor whose anchor row is gone: read from the first page.
	fs := newFullServer(t, seedWideService)
	first := callersOfService(t, fs.sess, nil)
	cursor := first.wire.NextCursor
	if cursor == "" {
		t.Fatalf("no cursor:\n%s", first.text)
	}
	commitNewRun(t, fs.reg, func(ctx context.Context, reg *registry.Registry, runID int64) {
		seedWideServiceNamed(ctx, reg, runID, map[string]string{"Caller09": "Caller09Renamed"})
	})
	gone := callersOfService(t, fs.sess, map[string]any{"cursor": cursor})
	if gone.res.IsError {
		t.Fatalf("anchor_gone is a recoverable condition, got isError:\n%s", gone.text)
	}
	if len(gone.wire.Items) != 0 || !strings.Contains(gone.text, "anchor_gone") ||
		!strings.Contains(gone.text, "without cursor") {
		t.Errorf("anchor_gone guidance missing:\n%s", gone.text)
	}

	// A forged cursor is a malformed argument, still refused.
	bad := callersOfService(t, fs.sess, map[string]any{"cursor": "not-a-cursor"})
	refusedAs(t, bad, codeInvalidCursor, "a forged cursor")

	// The front door asked for a graph-backed action before the project is resolved.
	nog := newFullServer(t, seedChain, withProfile(config.MCPCompact), func(d *Deps) { d.Graph = nil })
	for _, action := range []string{"context", "impact", "tests", "handoff"} {
		res := callTool(t, nog.sess, "graphlume", map[string]any{"action": action, "name": "Entry", "query": "change entry"})
		text := resultText(res)
		if res.IsError || !strings.Contains(text, "graphlume resolve") {
			t.Errorf("%s with no resolved graph: isError=%t\n%s", action, res.IsError, text)
		}
	}
}
