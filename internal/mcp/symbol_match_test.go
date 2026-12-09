package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestSymbolMatchPrefixPages(t *testing.T) {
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
