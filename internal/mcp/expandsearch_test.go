package mcp

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	devctx "github.com/sutrakam/graphlume/internal/context"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// seedExpansion is the semantic seed plus a file the query "card" does not
// match and two expand terms do, and one only a single expand term matches.
func seedExpansion(s *semanticSeeded) func(context.Context, *registry.Registry, int64) {
	return func(ctx context.Context, reg *registry.Registry, runID int64) {
		s.seed(ctx, reg, runID)
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		for _, f := range []struct{ path, text, sym string }{
			{"billing/settle.go", "package billing\n// Settle sends the authorised amount to the processor.\nfunc Settle() {}\n", "Settle"},
			{"web/sale.go", "package web\n// RenderSale draws the settle-up sale.\nfunc RenderSale() {}\n", "RenderSale"},
		} {
			file := model.File{Path: f.path, Language: "go", ContentHash: "h-" + f.path, ParseStatus: "ok"}
			id, err := w.AddFile(ctx, &file)
			if err != nil {
				panic(err)
			}
			if err := w.IndexFileText(ctx, id, f.path, f.text); err != nil {
				panic(err)
			}
			sid, err := w.AddSymbol(ctx, &model.Symbol{
				FileID: id, Kind: model.KindFunction, Name: f.sym, FQN: f.path + ":" + f.sym,
				Range:      model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 3}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
			})
			if err != nil {
				panic(err)
			}
			s.ids[f.sym] = sid
		}
		_ = w.Flush(ctx)
		_ = w.Close()
	}
}

func structuredItems(t *testing.T, raw any) []Item {
	t.Helper()
	b, _ := json.Marshal(raw)
	var out struct {
		Items []Item `json:"items"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out.Items
}

func TestSearchExpandFindsAgentExpansionLeads(t *testing.T) {
	parallelTest(t)
	seeded := &semanticSeeded{}
	fs := newFullServer(t, seedExpansion(seeded))
	text, res := answer(t, fs.sess, "search", map[string]any{
		"query": "card", "expand": []string{"settle", "settles", "processor", "OR", "card"},
	})
	if res.IsError {
		t.Fatalf("search with expand failed:\n%s", text)
	}
	rows := regexp.MustCompile(`(?m)^- file .*$`).FindAllString(text, -1)
	var order []string
	for _, r := range rows {
		order = append(order, strings.Fields(r)[2])
	}
	if len(rows) < 2 || order[0] != "pay/gateway.go" {
		t.Fatalf("the query's own match is not first: %q\n%s", order, text)
	}
	settle := -1
	for i, p := range order {
		switch p {
		case "billing/settle.go":
			settle = i
		case "web/sale.go":
			t.Errorf("a file one expand term matches was listed:\n%s", text)
		}
	}
	if settle < 0 {
		t.Fatalf("the file two expand terms match is missing:\n%s", text)
	}
	if !strings.Contains(rows[settle], "[discovery_mode=agent_expansion]") {
		t.Errorf("the expansion-only row is not tagged: %q", rows[settle])
	}
	if strings.Contains(text, "confidence=") {
		t.Errorf("a search result carries a confidence:\n%s", text)
	}
	for _, it := range structuredItems(t, res.StructuredContent) {
		if it.Confidence != "" {
			t.Errorf("structured item %+v carries a confidence", it)
		}
		if it.Path == "billing/settle.go" &&
			(it.DiscoveryMode != devctx.DiscoveryModeAgentExpansion || !strings.Contains(it.Why, `"processor" and "settle"`)) {
			t.Errorf("structured expansion lead %+v: want discovery_mode agent_expansion and its matched terms", it)
		}
	}
	if !strings.Contains(text, "Ignored 2 of 5 expand terms") {
		t.Errorf("no note says which expand terms were dropped:\n%s", text)
	}

	// Without expand, the plain lexical answer, untouched.
	plain, _ := answer(t, fs.sess, "search", map[string]any{"query": "card"})
	if strings.Contains(plain, "settle.go") || strings.Contains(plain, "expand") {
		t.Errorf("expand leaked into a search that did not pass it:\n%s", plain)
	}
}

func TestSearchExpandFusesInHybridDeterministically(t *testing.T) {
	parallelTest(t)
	seeded := &semanticSeeded{}
	fs := newFullServer(t, seedExpansion(seeded),
		withSemantic(namedSemantic{seeded: seeded, names: []string{"RenderBanner", "CapturePayment"}}))
	args := map[string]any{"query": "card", "expand": []string{"processor", "settle"}}
	first, res := answer(t, fs.sess, "search", args)
	if res.IsError {
		t.Fatalf("hybrid search with expand failed:\n%s", first)
	}
	for _, want := range []string{"web/banner.go:3  [discovery_mode=semantic_seed]", "billing/settle.go  [discovery_mode=agent_expansion]"} {
		if !strings.Contains(first, want) {
			t.Errorf("hybrid with expand does not list %q:\n%s", want, first)
		}
	}
	if again, _ := answer(t, fs.sess, "search", map[string]any{"query": "card", "expand": []string{"settle", "processor"}}); withoutStanding(again) != withoutStanding(first) {
		t.Fatalf("the order of the expand terms changed the answer:\n%s\n---\n%s", first, again)
	}
	for i := 0; i < 50; i++ {
		if again, _ := answer(t, fs.sess, "search", args); withoutStanding(again) != withoutStanding(first) {
			t.Fatalf("run %d differs:\n%s\n---\n%s", i, first, again)
		}
	}

	semantic, _ := answer(t, fs.sess, "search", map[string]any{"query": "card", "mode": "semantic", "expand": []string{"settle", "processor"}})
	if !strings.Contains(semantic, "The expand terms were not searched") || strings.Contains(semantic, "agent_expansion") {
		t.Errorf("mode semantic does not say it left the expand terms out:\n%s", semantic)
	}
}

func TestContextAndPromptTakeExpand(t *testing.T) {
	parallelTest(t)
	seeded := &semanticSeeded{}
	fs := newFullServer(t, seedExpansion(seeded))
	task := "where do we charge the customer"

	// An expansion lead has no confidence, so it is under context's default
	// floor of medium, as a text match is.
	plain, _ := answer(t, fs.sess, "context", map[string]any{"task": task, "min_confidence": "low"})
	if strings.Contains(plain, "Settle") {
		t.Fatalf("the fixture is wrong: the task's own words reach Settle:\n%s", plain)
	}
	text, res := answer(t, fs.sess, "context", map[string]any{"task": task, "min_confidence": "low",
		"expand": []string{"settle", "processor"}})
	if res.IsError {
		t.Fatalf("context with expand failed:\n%s", text)
	}
	var found bool
	for _, it := range structuredItems(t, res.StructuredContent) {
		if it.Name == "Settle" {
			found = true
			if it.DiscoveryMode != devctx.DiscoveryModeAgentExpansion || it.Confidence != "" {
				t.Errorf("context's expansion lead = %+v, want discovery_mode only", it)
			}
		}
	}
	if !found {
		t.Fatalf("context did not use the expand terms:\n%s", text)
	}
	// The pack cache is keyed by the expand terms: the plain question is
	// answered without them again.
	if again, _ := answer(t, fs.sess, "context", map[string]any{"task": task, "min_confidence": "low"}); withoutStanding(again) != withoutStanding(plain) {
		t.Errorf("a cached pack with expand terms answered the question without them:\n%s", again)
	}
}

func TestPromptGroundingTakesExpand(t *testing.T) {
	parallelTest(t)
	seeded := &semanticSeeded{}
	// No repository root: grounding offers only files it finds on disk
	// under one, and this index's files are rows, not files.
	fs := newFullServer(t, seedExpansion(seeded), func(d *Deps) {
		d.Config.PromptGrounding.Enabled = true
		d.Config.PromptGrounding.TimeoutMS = 5000
		d.Config.RepoRoot = ""
	})
	args := map[string]any{"task": "where do we charge the customer", "mode": "always",
		"expand": []string{"settle", "processor", "a b"}}
	text, res := answer(t, fs.sess, "prompt", args)
	if res.IsError {
		t.Fatalf("prompt with expand failed:\n%s", text)
	}
	var found bool
	for _, it := range structuredItems(t, res.StructuredContent) {
		if it.Path == "billing/settle.go" {
			found = true
			if it.DiscoveryMode != devctx.DiscoveryModeAgentExpansion || it.Confidence != "" {
				t.Errorf("grounded expansion lead = %+v, want discovery_mode only", it)
			}
		}
		if it.Path == "web/sale.go" {
			t.Errorf("a file one expand term matches was grounded: %+v", it)
		}
	}
	if !found {
		t.Fatalf("prompt grounding did not use the expand terms:\n%s", text)
	}
	if !strings.Contains(text, "Ignored 1 of 3 expand terms") {
		t.Errorf("no note says which expand term was dropped:\n%s", text)
	}
}

// TestFrontDoorPassesExpand: on the compact profile expand is an argument of
// the one tool, not a new tool.
func TestFrontDoorPassesExpand(t *testing.T) {
	parallelTest(t)
	seeded := &semanticSeeded{}
	fs := newFullServer(t, seedExpansion(seeded), withProfile(config.MCPCompact))
	if tools := fs.srv.Tools(); len(tools) != 1 {
		t.Fatalf("compact exposes %v", tools)
	}
	text, res := answer(t, fs.sess, "graphlume", map[string]any{"action": "search", "query": "card",
		"expand": []string{"settle", "processor"}})
	if res.IsError || !strings.Contains(text, "billing/settle.go  [discovery_mode=agent_expansion]") {
		t.Errorf("the front door's search did not use expand:\n%s", text)
	}
}
