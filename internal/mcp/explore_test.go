package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

func TestExploreTool(t *testing.T) {
	parallelTest(t)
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
	parallelTest(t)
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

func TestExploreImpactMatchesImpactTool(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedMixedConfidence, withProfile(config.MCPFull))

	_, impRes := answer(t, fs.sess, "impact", map[string]any{"symbol": "Login", "path": "auth/Login.java"})
	if impRes.IsError {
		t.Fatalf("impact error: %v", impRes)
	}
	rawImp, _ := json.Marshal(impRes.StructuredContent)
	var impResp Response
	_ = json.Unmarshal(rawImp, &impResp)

	_, expRes := answer(t, fs.sess, "explore", map[string]any{"name": "Login", "path": "auth/Login.java"})
	if expRes.IsError {
		t.Fatalf("explore error: %v", expRes)
	}
	rawExp, _ := json.Marshal(expRes.StructuredContent)
	var expResp Response
	_ = json.Unmarshal(rawExp, &expResp)

	var expImpactName string
	for _, it := range expResp.Items {
		if it.Kind == "impact" {
			expImpactName = it.Name
			break
		}
	}
	if expImpactName == "" {
		t.Fatalf("explore returned no impact item: %+v", expResp.Items)
	}
	// impact's Summary says "<N> affected symbol(s)..." or reach.summary() matches
	if !strings.Contains(impResp.Summary, expImpactName) {
		t.Errorf("explore impact %q does not match impact summary %q", expImpactName, impResp.Summary)
	}
}

// seedHub indexes Hub with 15 callers, more than explore lists by default.
func seedHub(t *testing.T) func(ctx context.Context, reg *registry.Registry, runID int64) {
	return func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()

		f := model.File{Path: "hub.go", Language: "go", ContentHash: "h1", ParseStatus: "ok"}
		fid, _ := w.AddFile(ctx, &f)
		hubID, _ := w.AddSymbol(ctx, &model.Symbol{
			FileID: fid, Kind: model.KindFunction, Name: "Hub", FQN: "pkg.Hub", Exported: true,
			Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 10}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		})
		var edges []model.Edge
		for i := range 15 {
			cID, _ := w.AddSymbol(ctx, &model.Symbol{
				FileID: fid, Kind: model.KindFunction, Name: fmt.Sprintf("Caller%02d", i), FQN: fmt.Sprintf("pkg.Caller%02d", i),
				Range:      model.Range{Start: model.Position{Line: 20 + i}, End: model.Position{Line: 20 + i}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
			})
			edges = append(edges, model.Edge{
				SrcID: cID, DstID: hubID, Kind: model.EdgeCalls,
				Confidence: model.ConfidenceHigh,
				Evidence: model.Evidence{
					FilePath: "hub.go",
					Range:    model.Range{Start: model.Position{Line: 20 + i}},
					Source:   model.SourceSourceCode,
				},
			})
		}
		_ = w.Flush(ctx)
		_ = w.Close()
		_, _ = reg.AddResolvedEdges(ctx, runID, edges)
	}
}

func TestExploreMarksListTruncation(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedHub(t), withProfile(config.MCPFull))

	_, res := answer(t, fs.sess, "explore", map[string]any{"name": "Hub"})
	if res.IsError {
		t.Fatalf("explore error: %v", res)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var got Response
	_ = json.Unmarshal(raw, &got)

	if !got.Truncated {
		t.Error("Truncated = false, want true when callers exceed limit")
	}
	found := false
	for _, n := range got.Notes {
		if strings.Contains(n, "Call 'callers' for all 15 caller(s) of Hub") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf(`Notes = %v, want note containing "Call 'callers' for all 15 caller(s) of Hub"`, got.Notes)
	}
}

// An MCP answer is for an agent: it never points the reader at the portal.
func TestExploreNoPortalNote(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPFull))
	res, err := fs.sess.CallTool(context.Background(), &sdk.CallToolParams{
		Name:      "explore",
		Arguments: map[string]any{"name": "middle"},
	})
	if err != nil {
		t.Fatalf("call explore: %v", err)
	}
	raw, _ := json.Marshal(res)
	for _, banned := range []string{"graphlume ui", "portal"} {
		if strings.Contains(strings.ToLower(string(raw)), banned) {
			t.Errorf("explore answer mentions %q: %s", banned, raw)
		}
	}
}

// TestExploreNamesAToolTheAgentCanCall: when explore shows only some of a
// symbol's callers or callees it says where the rest are. It said "callers
// lists all N caller(s)", which on the compact profile names a tool that
// does not exist there (callers is an action of graphlume), and reads as if
// this answer listed them all.
func TestExploreNamesAToolTheAgentCanCall(t *testing.T) {
	parallelTest(t)
	for profile, want := range map[config.MCPProfile]string{
		config.MCPFull:    "Call 'callers' for all 15 caller(s) of Hub.",
		config.MCPCompact: `Call graphlume {action: "callers"} for all 15 caller(s) of Hub.`,
	} {
		fs := newFullServer(t, seedHub(t), withProfile(profile))
		tool, args := "explore", map[string]any{"name": "Hub"}
		if profile == config.MCPCompact {
			tool, args = "graphlume", map[string]any{"action": "explore", "name": "Hub"}
		}
		got := resultText(callTool(t, fs.sess, tool, args))
		if !strings.Contains(got, "of 15 caller(s)") {
			t.Fatalf("%s: the fixture no longer cuts the callers short:\n%s", profile, got)
		}
		if !strings.Contains(got, want) {
			t.Errorf("%s: the answer does not say %q:\n%s", profile, want, got)
		}
		if strings.Contains(got, "callers lists all") {
			t.Errorf("%s: the answer reads as if it listed every caller:\n%s", profile, got)
		}
	}
}
