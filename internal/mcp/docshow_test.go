package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func seedDocumented(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	defer w.Close()
	f := model.File{Path: "svc/refund.go", Language: "go", ContentHash: "d1", ParseStatus: "ok"}
	fid, _ := w.AddFile(ctx, &f)
	_, _ = w.AddSymbol(ctx, &model.Symbol{
		FileID: fid, Kind: model.KindFunction, Name: "IssueRefund", FQN: "svc.IssueRefund", Exported: true,
		Range:      model.Range{Start: model.Position{Line: 5}, End: model.Position{Line: 9}},
		Signature:  "func IssueRefund(id string) error",
		Doc:        "IssueRefund returns the captured amount to the customer's card.",
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
	})
	_ = w.Flush(ctx)
}

func TestSymbolShowsDoc(t *testing.T) {
	sess := newTestServer(t, seedDocumented)
	for _, args := range []map[string]any{
		{"name": "IssueRefund"},
		{"name": "IssueRef", "match": "prefix"},
	} {
		text := resultText(callTool(t, sess, "symbol", args))
		if !strings.Contains(text, "returns the captured amount") {
			t.Errorf("symbol %v does not show the doc:\n%s", args, text)
		}
	}
}
