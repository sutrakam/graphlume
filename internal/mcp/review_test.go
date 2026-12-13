package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// seedReview indexes svc/store.go (leaf, lines 1-5), svc/flow.go (middle and
// `fan` further callers of leaf) and svc/store_test.go (TestLeaf, which calls
// leaf), so a change to leaf has callers and a covering test to report.
func seedReview(fan int) func(context.Context, *registry.Registry, int64) {
	return func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		add := func(path string) int64 {
			f := model.File{Path: path, Language: "go", ContentHash: "h" + path, ParseStatus: "ok", SizeBytes: 100}
			id, _ := w.AddFile(ctx, &f)
			return id
		}
		sym := func(fileID int64, name string, line, end int) int64 {
			s := model.Symbol{
				FileID: fileID, Kind: model.KindFunction, Name: name, FQN: "svc." + name, Exported: true,
				Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: end}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
			}
			id, _ := w.AddSymbol(ctx, &s)
			return id
		}
		flow, store, tst := add("svc/flow.go"), add("svc/store.go"), add("svc/store_test.go")
		leaf := sym(store, "leaf", 1, 5)
		callers := []int64{sym(flow, "middle", 20, 30)}
		for i := 0; i < fan; i++ {
			callers = append(callers, sym(flow, fmt.Sprintf("caller%02d", i), 40+i*3, 42+i*3))
		}
		test := sym(tst, "TestLeaf", 1, 9)
		_ = w.Flush(ctx)
		_ = w.Close()
		var edges []model.Edge
		for _, c := range append(callers, test) {
			edges = append(edges, model.Edge{SrcID: c, DstID: leaf, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
				Evidence: model.Evidence{FilePath: "svc/flow.go", Range: model.Range{Start: model.Position{Line: 25}},
					Source: model.SourceSourceCode, Detail: "same package"}})
		}
		_, _ = reg.AddResolvedEdges(ctx, runID, edges)
	}
}

func reviewRepo(t *testing.T, edit string) string {
	t.Helper()
	root := changesRepo(t)
	if err := os.WriteFile(filepath.Join(root, "svc/store.go"), []byte(edit), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func reviewCall(t *testing.T, fs fullServer, extra map[string]any) string {
	t.Helper()
	args := map[string]any{"base": "HEAD", "head": "WORKTREE", "view": "review"}
	for k, v := range extra {
		args[k] = v
	}
	res := callTool(t, fs.sess, "changes", args)
	if res.IsError {
		t.Fatal(resultText(res))
	}
	return resultText(res)
}

func TestReviewViewListsChangedSymbolsCallersTests(t *testing.T) {
	parallelTest(t)
	root := reviewRepo(t, "package svc\nfunc leaf() { println(1) }\n")
	fs := newFullServer(t, seedReview(1), withRepoRoot(root))
	got := reviewCall(t, fs, nil)
	for _, want := range []string{"leaf", "println(1)", "middle", "TestLeaf"} {
		if !strings.Contains(got, want) {
			t.Errorf("review view lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "BROKEN CALLER") {
		t.Errorf("a body-only edit must not flag callers as broken:\n%s", got)
	}
}

func TestReviewViewFlagsBrokenCaller(t *testing.T) {
	parallelTest(t)
	// Line 1 is leaf's declaration: its signature moved, and middle (in a file
	// this change leaves alone) still calls the old one.
	root := reviewRepo(t, "package svc2\n")
	fs := newFullServer(t, seedReview(1), withRepoRoot(root))
	got := reviewCall(t, fs, nil)
	if !strings.Contains(got, "BROKEN CALLER") || !strings.Contains(got, "middle") {
		t.Errorf("a caller of an edited declaration in an untouched file must be flagged:\n%s", got)
	}
}

func TestReviewViewBudget(t *testing.T) {
	parallelTest(t)
	root := reviewRepo(t, "package svc\nfunc leaf() { println(1) }\n")
	fs := newFullServer(t, seedReview(60), withRepoRoot(root))
	small := reviewCall(t, fs, map[string]any{"budget": 300})
	big := reviewCall(t, fs, map[string]any{"budget": 20000})
	if len(small) >= len(big) {
		t.Fatalf("budget 300 gave %d bytes, budget 20000 gave %d", len(small), len(big))
	}
	rows := func(s string) string { _, r, _ := strings.Cut(s, "=== INFERRED ==="); return r }
	if len(rows(small)) > 300*4+400 {
		t.Errorf("budget 300 tokens answered %d bytes of rows", len(rows(small)))
	}
	if strings.Count(rows(big), "- caller") != 61 {
		t.Errorf("a 20000 token budget must hold all 61 callers:\n%s", big)
	}
	if !strings.Contains(strings.ToLower(small), "incomplete") && !strings.Contains(strings.ToLower(small), "truncated") {
		t.Errorf("a cut answer must say so:\n%s", small)
	}
	if !strings.Contains(small, "leaf") {
		t.Errorf("the changed symbol leads and survives any budget:\n%s", small)
	}
	res := callTool(t, fs.sess, "changes", map[string]any{"base": "HEAD", "head": "WORKTREE", "view": "review", "budget": 10})
	if !res.IsError {
		t.Error("a budget below the minimum must be refused")
	}
}
