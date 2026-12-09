package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// seedWide builds a root with many folders of different weight plus a loose
// file, so a rollup has to choose and fold.
func seedWide(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	for i := 0; i < 50; i++ {
		f := model.File{Path: fmt.Sprintf("d%02d/a.go", i), Language: "go", ContentHash: fmt.Sprintf("h%d", i), ParseStatus: "ok", SizeBytes: 10}
		id, _ := w.AddFile(ctx, &f)
		// Folder i holds i+1 definitions, so heavier folders have higher numbers.
		for j := 0; j <= i; j++ {
			s := model.Symbol{FileID: id, Kind: model.KindFunction, Name: fmt.Sprintf("F%d_%d", i, j), FQN: fmt.Sprintf("F%d_%d", i, j), Exported: true,
				Range: model.Range{Start: model.Position{Line: j + 1}, End: model.Position{Line: j + 2}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
			_, _ = w.AddSymbol(ctx, &s)
		}
	}
	f := model.File{Path: "main.go", Language: "go", ContentHash: "hm", ParseStatus: "ok", SizeBytes: 10}
	_, _ = w.AddFile(ctx, &f)
	_ = w.Flush(ctx)
	_ = w.Close()
}

func TestRollupTopChildren(t *testing.T) {
	fs := newFullServer(t, seedWide)
	res := callTool(t, fs.sess, "structure", map[string]any{"top": 36, "owners": false})
	if res.IsError {
		t.Fatalf("structure failed:\n%s", resultText(res))
	}
	rep := decodeReport(t, res)
	if len(rep.Children) != 36 {
		t.Fatalf("children = %d, want 36", len(rep.Children))
	}
	if rep.Children[0].Path != "d49/" || rep.Children[0].Kind != "dir" || rep.Children[0].Symbols != 50 {
		t.Errorf("heaviest child = %+v, want d49/ with 50 definitions", rep.Children[0])
	}
	for i := 1; i < len(rep.Children); i++ {
		if rep.Children[i].Symbols > rep.Children[i-1].Symbols {
			t.Errorf("children are not ordered by weight at %d", i)
		}
	}
	o := rep.Others
	if o == nil || o.Children != 15 || o.Files != 15 {
		t.Fatalf("others = %+v, want 15 folded children (14 folders and the loose file)", o)
	}
	// 14 lightest folders hold 1..14 definitions = 105.
	if o.Symbols != 105 {
		t.Errorf("others symbols = %d, want 105", o.Symbols)
	}
	if rep.TotalChildren != 51 || !rep.Truncated {
		t.Errorf("total_children = %d truncated = %v", rep.TotalChildren, rep.Truncated)
	}

	small := decodeReport(t, callTool(t, fs.sess, "structure", map[string]any{"top": 100, "owners": false}))
	if small.Others != nil || len(small.Children) != 51 {
		t.Errorf("a level that fits has no others bucket: %d children, others %+v", len(small.Children), small.Others)
	}
}

func decodeReport(t *testing.T, res *sdk.CallToolResult) folderReport {
	t.Helper()
	var rep folderReport
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatalf("structured answer does not decode: %v\n%s", err, raw)
	}
	return rep
}
