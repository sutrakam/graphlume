package mcp

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

func TestPackResolvesCitedLines(t *testing.T) {
	parallelTest(t)
	root, _ := skeletonFixture(t)
	fs := newFullServer(t, seedChain, withRepoRoot(root), withProfile(config.MCPCompact))

	res := callTool(t, fs.sess, "graphlume", map[string]any{"action": "pack", "query": "look at pkg/ok.go:4-5 first"})
	text := resultText(res)
	if res.IsError || !strings.Contains(text, "4: func Add(a, b int) int {") || !strings.Contains(text, "5: \treturn a + b") {
		t.Fatalf("cited lines are not returned as they are today:\n%s", text)
	}
	if strings.Contains(text, "3: // Add adds.") {
		t.Errorf("lines outside the citation were returned:\n%s", text)
	}
	if !strings.Contains(text, "declarations") {
		t.Errorf("declarations of the cited file are missing:\n%s", text)
	}

	res = callTool(t, fs.sess, "graphlume", map[string]any{"action": "pack", "query": "see .env:1", "max_tokens": 100})
	if !res.IsError {
		t.Errorf("a budget below the minimum must be refused")
	}
	res = callTool(t, fs.sess, "graphlume", map[string]any{"action": "pack", "query": "see .env:1"})
	if strings.Contains(resultText(res), skeletonCanary) {
		t.Errorf("pack served a secret-bearing file")
	}
}
