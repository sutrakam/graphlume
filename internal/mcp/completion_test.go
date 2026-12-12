package mcp

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func completePrompt(t *testing.T, fs fullServer, prompt, arg, value string) []string {
	t.Helper()
	res, err := fs.sess.Complete(context.Background(), &sdk.CompleteParams{
		Ref:      &sdk.CompleteReference{Type: "ref/prompt", Name: prompt},
		Argument: sdk.CompleteParamsArgument{Name: arg, Value: value},
	})
	if err != nil {
		t.Fatalf("complete %s.%s(%q): %v", prompt, arg, value, err)
	}
	return res.Completion.Values
}

// A prompt argument that names symbols completes from the index by name
// prefix, at most 20 values, and an argument that is not a symbol gets none.
func TestPromptArgCompletion(t *testing.T) {
	fs := newFullServer(t, seedChain)
	if got := completePrompt(t, fs, "plan_refactor", "symbol", "en"); !slices.Equal(got, []string{"entry"}) {
		t.Errorf("symbol prefix en = %v, want [entry]", got)
	}
	if got := completePrompt(t, fs, "plan_refactor", "symbol", "PUBLIC"); !slices.Equal(got, []string{"PublicUnused"}) {
		t.Errorf("a prefix folds case: %v", got)
	}
	// A comma-separated list completes its last name and keeps the rest.
	if got := completePrompt(t, fs, "review_change", "symbols", "entry, le"); !slices.Equal(got, []string{"entry, leaf"}) {
		t.Errorf("list completion = %v, want [entry, leaf]", got)
	}
	for _, c := range [][3]string{{"plan_refactor", "change", "en"}, {"plan_refactor", "symbol", ""}, {"plan_refactor", "symbol", "zzz"}, {"review_brief", "base", "en"}} {
		if got := completePrompt(t, fs, c[0], c[1], c[2]); len(got) != 0 {
			t.Errorf("%v completed to %v, want nothing", c, got)
		}
	}

	many := newFullServer(t, func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		f := model.File{Path: "a/a.go", Language: "go", ContentHash: "h", ParseStatus: "ok", SizeBytes: 10}
		fid, _ := w.AddFile(ctx, &f)
		for i := 0; i < 40; i++ {
			s := model.Symbol{FileID: fid, Kind: model.KindFunction, Name: fmt.Sprintf("Handle%02d", i), FQN: fmt.Sprintf("a.Handle%02d", i),
				Range: model.Range{Start: model.Position{Line: i*3 + 1}, End: model.Position{Line: i*3 + 2}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
			_, _ = w.AddSymbol(ctx, &s)
		}
		_ = w.Flush(ctx)
		_ = w.Close()
	})
	got := completePrompt(t, many, "plan_refactor", "symbol", "handle")
	if len(got) != 20 || got[0] != "Handle00" {
		t.Errorf("want 20 values from Handle00, got %d: %v", len(got), got)
	}
}
