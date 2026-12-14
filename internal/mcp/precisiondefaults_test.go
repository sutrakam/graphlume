package mcp

import (
	"strconv"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	devctx "github.com/sutrakam/graphlume/internal/context"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestContextServesLineRangesByDefault: context names each item's lines and
// leaves the source out unless view=bodies asks for it.
func TestContextServesLineRangesByDefault(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedTaskContextWithTiers)
	task := map[string]any{"task": "update the Service", "min_confidence": "low", "fresh": true}

	def := callTool(t, sess, "context", task)
	r := structured(t, def.StructuredContent)
	if def.IsError || len(r.Items) == 0 {
		t.Fatalf("no pack:\n%s", resultText(def))
	}
	for _, it := range r.Items {
		if it.Excerpt != "" {
			t.Errorf("%s carries source by default:\n%s", it.Name, it.Excerpt)
		}
	}
	text := resultText(def)
	if !strings.Contains(text, "pkg/service.go:1-10") {
		t.Errorf("the default answer does not give Service's line range:\n%s", text)
	}
	if !strings.Contains(text, "view=bodies") {
		t.Errorf("the default answer does not say how to get the source:\n%s", text)
	}

	task["view"] = "bodies"
	withBodies := structured(t, callTool(t, sess, "context", task).StructuredContent)
	served := false
	for _, it := range withBodies.Items {
		served = served || it.Excerpt != ""
	}
	if !served {
		t.Errorf("view=bodies served no source: %+v", withBodies.Items)
	}

	task["view"] = "everything"
	if text := resultText(callTool(t, sess, "context", task)); !strings.Contains(text, "invalid_argument") {
		t.Errorf("an unknown view is not refused:\n%s", text)
	}
}

// TestContextDefaultBudget: with no size given, context is assembled for the
// precision default; a caller's max_tokens or item cap is kept as given.
func TestContextDefaultBudget(t *testing.T) {
	parallelTest(t)
	b, _ := contextBudget(taskContextArgs{}, 200)
	if b.MaxTokensEstimate != contextDefaultTokens {
		t.Errorf("default budget is %d tokens, want %d", b.MaxTokensEstimate, contextDefaultTokens)
	}
	if b, _ := contextBudget(taskContextArgs{MaxTokens: 8000}, 200); b.MaxTokensEstimate != 8000 {
		t.Errorf("max_tokens 8000 became %d", b.MaxTokensEstimate)
	}
	b, _ = contextBudget(taskContextArgs{MaxFiles: 30}, 200)
	if b.MaxFiles != 30 || b.MaxTokensEstimate != contextDefaultTokens {
		t.Errorf("max_files 30 gave %d files at %d tokens, want 30 at %d", b.MaxFiles, b.MaxTokensEstimate, contextDefaultTokens)
	}
	if contextDefaultTokens >= devctx.DefaultMaxTokensEstimate {
		t.Errorf("the MCP default (%d) is not smaller than the engine's (%d)", contextDefaultTokens, devctx.DefaultMaxTokensEstimate)
	}
}

// TestContextAndPackFloorDefault: context and pack leave out low
// relationships unless the caller names a floor.
func TestContextAndPackFloorDefault(t *testing.T) {
	parallelTest(t)
	if got, _ := parseContextMinConfidence(""); got != precisionFloor || precisionFloor != model.ConfidenceMedium {
		t.Errorf("default floor is %q, want medium", got)
	}
	for _, raw := range []string{"low", "high", "exact"} {
		if got, _ := parseContextMinConfidence(raw); string(got) != raw {
			t.Errorf("explicit %q became %q", raw, got)
		}
	}
	if _, err := parseContextMinConfidence("probable"); err == nil {
		t.Error("an unknown tier is accepted")
	}
}

// TestPackPrecisionDefaults: pack fills its default budget, gives a symbol's
// line range rather than its body, and lists only medium and stronger
// relationships unless asked; explicit values are kept.
func TestPackPrecisionDefaults(t *testing.T) {
	parallelTest(t)
	root, _ := skeletonFixture(t)
	fs := newFullServer(t, seedChain, withRepoRoot(root), withProfile(config.MCPCompact))

	def := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "pack", "symbols": []string{"entry"}}))
	if !strings.Contains(def, "estimated tokens") || !strings.Contains(def, " of "+strconv.Itoa(packDefaultTokens)+" estimated tokens") {
		t.Errorf("pack's default budget is not %d:\n%s", packDefaultTokens, def)
	}
	if !strings.Contains(def, "view=bodies") || !strings.Contains(def, "min_confidence=low") {
		t.Errorf("the default pack does not say what it left out:\n%s", def)
	}

	asked := resultText(callTool(t, fs.sess, "graphlume", map[string]any{
		"action": "pack", "symbols": []string{"entry"}, "budget": 6000, "min_confidence": "low", "view": "bodies",
	}))
	if !strings.Contains(asked, " of 6000 estimated tokens") {
		t.Errorf("an explicit budget is not kept:\n%s", asked)
	}
	if strings.Contains(asked, "min_confidence=low for all") || strings.Contains(asked, "pass view=bodies") {
		t.Errorf("explicit floor and view still report the defaults:\n%s", asked)
	}
}
