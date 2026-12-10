package mcp

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func batchItems(pairs ...[2]any) []any {
	var out []any
	for _, p := range pairs {
		out = append(out, map[string]any{"action": p[0], "args": p[1]})
	}
	return out
}

func TestBatchSharesHeader(t *testing.T) {
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{
		"action": "batch",
		"items": batchItems(
			[2]any{"callers", map[string]any{"name": "leaf"}},
			[2]any{"callees", map[string]any{"name": "entry"}},
		),
	}))
	if n := strings.Count(text, "index_revision:"); n != 1 {
		t.Fatalf("batch carries %d headers, want 1:\n%s", n, text)
	}
	if !strings.Contains(text, "[1] callers") || !strings.Contains(text, "[2] callees") {
		t.Fatalf("items are not told apart:\n%s", text)
	}
}

func TestBatchPerItemReliability(t *testing.T) {
	subs := []batchResult{
		{action: "callers", resp: &Response{IndexRevision: 3, IndexStatus: "complete", Summary: "2 callers."}},
		{action: "callees", resp: &Response{IndexRevision: 3, IndexStatus: "complete",
			Summary:     "UNRELIABLE — most calls are unbound. 0 callees.",
			Reliability: &Reliability{Level: ReliabilityLow, Lead: "most calls are unbound"}}},
	}
	out := mergeBatch(subs)
	if out.Reliability == nil || out.Reliability.Level != ReliabilityLow {
		t.Fatalf("batch reliability = %+v, want the worst item's", out.Reliability)
	}
	var one, two string
	for _, n := range out.Notes {
		switch {
		case strings.HasPrefix(n, "[1] callers"):
			one = n
		case strings.HasPrefix(n, "[2] callees"):
			two = n
		}
	}
	if strings.Contains(one, "UNRELIABLE") || !strings.Contains(two, "UNRELIABLE") {
		t.Fatalf("reliability leaked across items:\n1: %q\n2: %q", one, two)
	}
}

func TestBatchRefusesWriteActions(t *testing.T) {
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	cases := map[string][]any{
		"write":  batchItems([2]any{"callers", map[string]any{"name": "leaf"}}, [2]any{"replace_body", map[string]any{"name": "leaf"}}),
		"rename": batchItems([2]any{"rename", map[string]any{"name": "leaf", "new_name": "x"}}),
		"nested": batchItems([2]any{"batch", nil}),
		"nine": batchItems(
			[2]any{"overview", nil}, [2]any{"overview", nil}, [2]any{"overview", nil}, [2]any{"overview", nil},
			[2]any{"overview", nil}, [2]any{"overview", nil}, [2]any{"overview", nil}, [2]any{"overview", nil},
			[2]any{"overview", nil}),
	}
	for name, items := range cases {
		res := callTool(t, fs.sess, "graphlume", map[string]any{"action": "batch", "items": items})
		if !res.IsError {
			t.Errorf("%s: batch was not refused:\n%s", name, resultText(res))
		}
	}
}
