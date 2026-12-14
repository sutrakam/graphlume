package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// seedPolyglotFrames holds one function per language the traces name:
// svc/flow.go middle, app/handlers.py handle and web/app.js render.
func seedPolyglotFrames(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	add := func(path, lang, name string, line, end int) {
		fid, _ := w.AddFile(ctx, &model.File{Path: path, Language: lang, ContentHash: "h" + path, ParseStatus: "ok", SizeBytes: 500})
		_, _ = w.AddSymbol(ctx, &model.Symbol{
			FileID: fid, Kind: model.KindFunction, Name: name, FQN: name,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: end}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		})
	}
	add("svc/flow.go", "go", "middle", 20, 30)
	add("app/handlers.py", "python", "handle", 10, 20)
	add("web/app.js", "javascript", "render", 5, 15)
	_ = w.Flush(ctx)
	_ = w.Close()
}

const (
	tbGo = "panic: boom\n\ngoroutine 1 [running]:\nexample.com/svc.middle(...)\n\t/app/svc/flow.go:25 +0x1d\n"
	tbPy = "Traceback (most recent call last):\n  File \"/srv/app/handlers.py\", line 15, in handle\n    raise ValueError(\"bad\")\nValueError: bad\n"
	tbJS = "Error: boom\n    at render (/srv/web/app.js:10:5)\n"
)

func TestTracebackMapsFrames(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedPolyglotFrames, withProfile(config.MCPCompact))
	for _, c := range []struct{ lang, trace, path, symbol string }{
		{"go", tbGo, "svc/flow.go", "middle"},
		{"python", tbPy, "app/handlers.py", "handle"},
		{"js", tbJS, "web/app.js", "render"},
	} {
		res := callTool(t, fs.sess, "graphlume", map[string]any{"action": "traceback", "content": c.trace})
		if res.IsError {
			t.Fatalf("%s: traceback failed:\n%s", c.lang, resultText(res))
		}
		r := structured(t, res.StructuredContent)
		if len(r.Items) == 0 || r.Items[0].Kind != "ranked_suspect" || r.Items[0].Name != c.symbol || r.Items[0].Path != c.path {
			t.Fatalf("%s: first item is not the ranked suspect %s %s: %+v", c.lang, c.path, c.symbol, r.Items)
		}
		if !strings.HasPrefix(r.Summary, "Top suspect: "+c.symbol) {
			t.Errorf("%s: summary: %s", c.lang, r.Summary)
		}
		if !strings.Contains(r.Items[0].Why, "rank 1 of 1") || !strings.Contains(r.Items[0].Why, "test coverage not checked") {
			t.Errorf("%s: the suspect names no ranking reasons: %s", c.lang, r.Items[0].Why)
		}
		if r.StackTrace == nil || r.StackTrace.Owned != 1 {
			t.Errorf("%s: structured trace: %+v", c.lang, r.StackTrace)
		}
	}
}

func TestFlowVerdictUnknownNamesGaps(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedDispatchBoundary, withProfile(config.MCPCompact))
	res := callTool(t, fs.sess, "graphlume", map[string]any{"action": "flow_verdict", "name": "entry", "query": "target"})
	if res.IsError {
		t.Fatalf("flow_verdict failed:\n%s", resultText(res))
	}
	r := structured(t, res.StructuredContent)
	if r.Flow == nil || r.Flow.Verdict != "UNKNOWN" || len(r.Flow.Gaps) == 0 {
		t.Fatalf("want UNKNOWN with gaps: %+v\n%s", r.Flow, resultText(res))
	}
	if !strings.HasPrefix(r.Summary, "UNKNOWN") || !strings.Contains(r.Flow.Gaps[0], "svc/flow.go:25") {
		t.Errorf("the gap is not named: %s / %v", r.Summary, r.Flow.Gaps)
	}
}

func TestFlowVerdictFoundAndNoFlow(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	found := structured(t, callTool(t, fs.sess, "graphlume", map[string]any{"action": "flow_verdict", "name": "entry", "query": "leaf"}).StructuredContent)
	if found.Flow == nil || found.Flow.Verdict != "FOUND" || !strings.HasPrefix(found.Summary, "FOUND") {
		t.Errorf("want FOUND: %+v %s", found.Flow, found.Summary)
	}
	none := structured(t, callTool(t, fs.sess, "graphlume", map[string]any{"action": "flow_verdict", "name": "leaf", "query": "entry"}).StructuredContent)
	if none.Flow == nil || none.Flow.Verdict == "FOUND" {
		t.Fatalf("a reversed flow must not be FOUND: %+v", none.Flow)
	}
	if none.Flow.Verdict == "NO_FLOW" && len(none.Flow.Gaps) != 0 {
		t.Errorf("NO_FLOW names gaps: %v", none.Flow.Gaps)
	}
	if none.Flow.Verdict == "UNKNOWN" && len(none.Flow.Gaps) == 0 {
		t.Errorf("UNKNOWN names no gaps")
	}
}
