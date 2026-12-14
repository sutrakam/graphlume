package mcp

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

func seedNames(names ...string) func(context.Context, *registry.Registry, int64) {
	return func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		f := model.File{Path: "billing/billing.go", Language: "go", ContentHash: "m1", ParseStatus: "ok"}
		fid, _ := w.AddFile(ctx, &f)
		for i, n := range names {
			sym := model.Symbol{
				FileID: fid, Kind: model.KindFunction, Name: n, FQN: "billing." + n, Exported: true,
				Range:      model.Range{Start: model.Position{Line: 3 + i*4}, End: model.Position{Line: 5 + i*4}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
			}
			_, _ = w.AddSymbol(ctx, &sym)
		}
		_ = w.Flush(ctx)
		_ = w.Close()
	}
}

func registryWith(t *testing.T, seed func(context.Context, *registry.Registry, int64)) (*registry.Registry, int64) {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	seed(ctx, reg, run.ID)
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return reg, run.ID
}

func TestMissingSymbolSuggestsNearNames(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedNames("Charge", "Refund"))
	text, res := answer(t, sess, "callers", map[string]any{"symbol": "Chargee"})
	if res.IsError {
		t.Fatalf("a miss is a recoverable answer:\n%s", text)
	}
	r := structured(t, res.StructuredContent)
	if !strings.HasPrefix(r.Summary, `No symbol named "Chargee"`) {
		t.Fatalf("summary changed: %q", r.Summary)
	}
	notes := strings.Join(r.Notes, "\n")
	if !strings.Contains(notes, "spelling only") || !strings.Contains(notes, "Charge") || strings.Contains(notes, "Refund") {
		t.Fatalf("notes should offer Charge as a spelling match and not Refund:\n%s", notes)
	}
}

func TestSuggestionsBoundedAndTimed(t *testing.T) {
	parallelTest(t)
	var names []string
	for i := 0; i < 12; i++ {
		names = append(names, fmt.Sprintf("Charge%c", 'A'+i))
	}
	ctx := context.Background()
	reg, run := registryWith(t, seedNames(names...))
	// 30 s, not 1: this checks the bound on results, and a loaded race shard
	// can take over a second for the lookup itself.
	got, complete, err := reg.NearNames(ctx, run, "Charge", 5, 30*time.Second)
	if err != nil || !complete {
		t.Fatalf("near names: complete=%v err=%v", complete, err)
	}
	if len(got) == 0 || len(got) > 5 {
		t.Fatalf("got %d near names, want 1 to 5: %v", len(got), got)
	}
	// An exhausted deadline is respected and said, never a hang or a claim of completeness.
	start := time.Now()
	_, complete, err = reg.NearNames(ctx, run, "Charge", 5, time.Nanosecond)
	if err != nil {
		t.Fatalf("a deadline is not an error: %v", err)
	}
	if complete {
		t.Fatal("a lookup past its deadline must not claim to be complete")
	}
	if time.Since(start) > time.Second {
		t.Fatalf("deadline not respected: %v", time.Since(start))
	}
}

func TestNoSuggestionsSaysSo(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedNames("Charge", "Refund"))
	_, res := answer(t, sess, "callers", map[string]any{"symbol": "Zzqxjw"})
	r := structured(t, res.StructuredContent)
	notes := strings.Join(r.Notes, "\n")
	if !strings.Contains(notes, "No indexed name is spelled like that") || !strings.Contains(notes, "not proof") {
		t.Fatalf("an empty suggestion list must say absence is not proof:\n%s", notes)
	}
}
