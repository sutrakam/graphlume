package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

func TestSymbolMatchPrefixPages(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		f := model.File{Path: "a.go", Language: "go", ContentHash: "h", ParseStatus: "ok", SizeBytes: 10}
		fid, err := w.AddFile(ctx, &f)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 60 {
			s := model.Symbol{FileID: fid, Name: fmt.Sprintf("Handle%02d", i), FQN: fmt.Sprintf("a.Handle%02d", i),
				Kind: model.KindFunction, Range: model.Range{Start: model.Position{Line: i + 1}, End: model.Position{Line: i + 1}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode, Exported: true}
			if _, err = w.AddSymbol(ctx, &s); err != nil {
				t.Fatal(err)
			}
		}
		_ = w.Flush(ctx)
		_ = w.Close()
	})
	read := func(args map[string]any) Response {
		_, res := answer(t, fs.sess, "symbol", args)
		raw, _ := json.Marshal(res.StructuredContent)
		var r Response
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	exact := read(map[string]any{"name": "handle"})
	if len(exact.Items) != 0 {
		t.Errorf("exact match found %d items for a prefix", len(exact.Items))
	}
	p1 := read(map[string]any{"name": "handle", "match": "prefix"})
	if len(p1.Items) != 50 || !p1.Truncated || p1.Page == nil || p1.Page.NextOffset != 50 {
		t.Fatalf("page 1: %d items truncated=%v page=%+v", len(p1.Items), p1.Truncated, p1.Page)
	}
	p2 := read(map[string]any{"name": "handle", "match": "prefix", "offset": 50})
	if len(p2.Items) != 10 || p2.Truncated {
		t.Errorf("page 2: %d items truncated=%v", len(p2.Items), p2.Truncated)
	}
	fz := read(map[string]any{"name": "handl", "match": "fuzzy"})
	if len(fz.Items) == 0 {
		t.Errorf("fuzzy found nothing")
	}
	_, bad := answer(t, fs.sess, "symbol", map[string]any{"name": "x", "match": "regex"})
	if !bad.IsError {
		t.Errorf("an unknown match mode was accepted")
	}
}

// TestSymbolMatchHonoursWithinAndFloor pins that match=prefix|fuzzy narrow by
// within before paging (so a page is never empty while matches lie further
// on) and apply min_confidence the way the exact lookup does.
func TestSymbolMatchHonoursWithinAndFloor(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		add := func(path, name string, line int, conf model.Confidence) {
			f := model.File{Path: path, Language: "go", ContentHash: "h" + path, ParseStatus: "ok", SizeBytes: 10}
			fid, err := w.AddFile(ctx, &f)
			if err != nil {
				t.Fatal(err)
			}
			s := model.Symbol{FileID: fid, Name: name, FQN: path + "." + name,
				Kind: model.KindFunction, Range: model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line}},
				Confidence: conf, Source: model.SourceSourceCode, Exported: true}
			if _, err = w.AddSymbol(ctx, &s); err != nil {
				t.Fatal(err)
			}
		}
		for i := range 60 {
			add(fmt.Sprintf("a%02d.go", i), fmt.Sprintf("Handle%02d", i), 1, model.ConfidenceHigh)
		}
		for i := range 5 {
			add(fmt.Sprintf("b/b%d.go", i), fmt.Sprintf("HandleB%02d", i), 1, model.ConfidenceHigh)
		}
		add("c.go", "HandleLow", 1, model.ConfidenceLow)
		_ = w.Flush(ctx)
		_ = w.Close()
	})
	read := func(args map[string]any) Response {
		_, res := answer(t, fs.sess, "symbol", args)
		raw, _ := json.Marshal(res.StructuredContent)
		var r Response
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	for _, mode := range []string{"prefix", "fuzzy"} {
		in := read(map[string]any{"name": "handle", "match": mode, "within": "b"})
		if len(in.Items) != 5 || in.Truncated {
			t.Errorf("%s within b: %d items truncated=%v; want the 5 under b/", mode, len(in.Items), in.Truncated)
		}
		for _, it := range in.Items {
			if !strings.HasPrefix(it.Path, "b/") {
				t.Errorf("%s within b returned %s", mode, it.Path)
			}
		}
		low := read(map[string]any{"name": "handlelow", "match": mode, "min_confidence": "high"})
		for _, it := range low.Items {
			if it.Name == "HandleLow" {
				t.Errorf("%s: a low definition passed a high floor", mode)
			}
		}
	}
	p2 := read(map[string]any{"name": "handle", "match": "prefix", "offset": 50, "min_confidence": "high"})
	if len(p2.Items) != 15 {
		t.Errorf("page 2 at high: %d items; want 15", len(p2.Items))
	}
	if !strings.Contains(strings.Join(p2.Notes, "\n"), "lower-confidence") {
		t.Errorf("page 2 at high carries no floor note: %v", p2.Notes)
	}
}
