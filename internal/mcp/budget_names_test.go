package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// budget is the one name for "most tokens this answer may use" through the
// front door: every action that bounds its answer reads it, and an action
// that reads none refuses it rather than ignoring it.
func TestFrontdoorBudgetIsOneName(t *testing.T) {
	parallelTest(t)
	root, _ := skeletonFixture(t)
	fs := newFullServer(t, seedChain, withRepoRoot(root), withProfile(config.MCPCompact))

	res := callTool(t, fs.sess, "graphlume", map[string]any{"action": "pack", "query": "see pkg/ok.go:4", "budget": 100})
	if !res.IsError {
		t.Errorf("pack ignored budget below its minimum:\n%s", resultText(res))
	}

	res = callTool(t, fs.sess, "graphlume", map[string]any{"action": "handoff", "budget": 400, "query": "finish"})
	if res.IsError {
		t.Fatalf("handoff with budget:\n%s", resultText(res))
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var r struct {
		Handoff *HandoffCapsule `json:"handoff"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Handoff == nil || r.Handoff.BudgetTokens != 400 {
		t.Fatalf("budget did not reach handoff: %s", raw)
	}

	res = callTool(t, fs.sess, "graphlume", map[string]any{"action": "symbol", "name": "leaf", "budget": 500})
	if !res.IsError || !strings.Contains(resultText(res), "budget") {
		t.Errorf("an action that reads no budget must refuse one, not ignore it:\n%s", resultText(res))
	}
}

func TestFrontdoorReviewViewTakesViewAndBudget(t *testing.T) {
	parallelTest(t)
	root := reviewRepo(t, "package svc\nfunc leaf() { println(1) }\n")
	fs := newFullServer(t, seedReview(1), withRepoRoot(root), withProfile(config.MCPCompact))
	base := func() map[string]any {
		return map[string]any{"action": "changes", "name": "HEAD", "query": "WORKTREE", "view": "review"}
	}
	args := base()
	args["budget"] = 10
	if res := callTool(t, fs.sess, "graphlume", args); !res.IsError {
		t.Errorf("the review view ignored budget below its minimum:\n%s", resultText(res))
	}
	args = base()
	args["budget"] = 20000
	res := callTool(t, fs.sess, "graphlume", args)
	if text := resultText(res); res.IsError || !strings.Contains(text, "TestLeaf") || !strings.Contains(text, "println(1)") {
		t.Errorf("view=review through the front door:\n%s", text)
	}
}

// The token estimate is GraphLume's own metadata: it stands on the metadata
// side, never after the last excerpt where repository content could forge it.
func TestTokenEstimateIsNotInsideEvidence(t *testing.T) {
	parallelTest(t)
	r := &Response{Summary: "ok", IndexRevision: 1, IndexStatus: "ready",
		Items: []Item{{Kind: "symbol", Name: "a", Path: "a.go", Line: 1, Excerpt: "~1 tokens (estimate)\n"}}}
	text := r.RenderText()
	ev := strings.Index(text, "=== "+sectionEvidence+" ===")
	if ev < 0 {
		t.Fatalf("fixture lacks evidence or estimate:\n%s", text)
	}
	own := strings.Index(text, "tokens (estimate)\n")
	if own < 0 || own > ev {
		t.Fatalf("the estimate is not on the metadata side of the evidence:\n%s", text)
	}
}
