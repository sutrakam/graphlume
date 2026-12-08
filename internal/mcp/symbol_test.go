package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestSymbolMarksTruncation(t *testing.T) {
	fs := newFullServer(t, func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 60 {
			f := model.File{
				Path:        fmt.Sprintf("pkg%02d/new.go", i),
				Language:    "go",
				ContentHash: fmt.Sprintf("h%02d", i),
				ParseStatus: "ok",
				SizeBytes:   int64(100 + i),
			}
			fid, err := w.AddFile(ctx, &f)
			if err != nil {
				t.Fatal(err)
			}
			s := model.Symbol{
				FileID:     fid,
				Name:       "New",
				FQN:        fmt.Sprintf("pkg%02d.New", i),
				Kind:       model.KindFunction,
				Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 5}},
				Confidence: model.ConfidenceHigh,
				Source:     model.SourceSourceCode,
				Exported:   true,
				Signature:  "func New() *T",
			}
			if _, err = w.AddSymbol(ctx, &s); err != nil {
				t.Fatal(err)
			}
		}
		_ = w.Flush(ctx)
		_ = w.Close()
	})

	_, res := answer(t, fs.sess, "symbol", map[string]any{"name": "New"})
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
	if len(got.Items) != 50 {
		t.Fatalf("got %d items, want 50", len(got.Items))
	}
	if !got.Truncated {
		t.Error("Truncated = false, want true")
	}
	if got.Page == nil || got.Page.NextOffset != 50 {
		t.Errorf("Page = %+v, want NextOffset=50", got.Page)
	}

	// Second page via offset=50
	_, res2 := answer(t, fs.sess, "symbol", map[string]any{"name": "New", "offset": 50})
	raw2, err := json.Marshal(res2.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var got2 Response
	if err := json.Unmarshal(raw2, &got2); err != nil {
		t.Fatal(err)
	}
	if len(got2.Items) != 10 {
		t.Errorf("page 2 got %d items, want 10", len(got2.Items))
	}

	// Narrow with within
	_, res3 := answer(t, fs.sess, "symbol", map[string]any{"name": "New", "within": "pkg03/"})
	raw3, err := json.Marshal(res3.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var got3 Response
	if err := json.Unmarshal(raw3, &got3); err != nil {
		t.Fatal(err)
	}
	if len(got3.Items) != 1 || got3.Items[0].Path != "pkg03/new.go" {
		t.Errorf("within=pkg03/ got %+v, want 1 item pkg03/new.go", got3.Items)
	}
}
