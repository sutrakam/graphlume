package mcp

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// An incremental update (watch, a hook pass, resolve) rewrites the committed
// run in place under the same ID. The etag and the changed-since-sent check
// must both see that as a new index state.

func TestEtagChangesAfterInPlaceUpdate(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile("compact"))
	args := map[string]any{"action": "search", "query": "entry"}
	before := etagOf(t, etagCall(t, fs, args))
	if before == "" {
		t.Fatal("answer carries no etag")
	}
	ctx := context.Background()
	run, err := fs.reg.CurrentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fs.reg.MarkMutated(ctx, run.ID)

	args["if_none_match"] = before
	res := etagCall(t, fs, args)
	if strings.Contains(res.Content[0].(*sdk.TextContent).Text, "not_modified") {
		t.Fatal("old etag answered not_modified after the run was updated in place")
	}
}

func TestChangedSinceSentAfterInPlaceUpdate(t *testing.T) {
	parallelTest(t)
	f := newDedupFixture(t)
	f.index(t, dedupPath, ledgerBody("original", 14), 1, 14, dedupSymbol)
	sess := f.connect(t)
	callTool(t, sess, "definition", map[string]any{"name": dedupSymbol})

	ctx := context.Background()
	run, err := f.reg.CurrentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	body := ledgerBody("rewritten", 14)
	file := &model.File{Path: dedupPath, Language: "java", ContentHash: fmt.Sprintf("inplace%d", len(body)), ParseStatus: "ok"}
	sym := model.Symbol{
		Kind: model.KindMethod, Name: dedupSymbol, FQN: "svc.Ledger#" + dedupSymbol, Exported: true,
		Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 14}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
	}
	if err := f.reg.ReplaceFile(ctx, run.ID, file, []model.Symbol{sym}, nil,
		registry.AllowCommittedRun(), registry.WithContent(body)); err != nil {
		t.Fatal(err)
	}
	got := resultText(callTool(t, sess, "callers", map[string]any{"name": dedupSymbol}))
	if noteLine(got) == "" {
		t.Fatalf("an in-place update changed lines sent earlier and the answer did not say so:\n%s", got)
	}
}
