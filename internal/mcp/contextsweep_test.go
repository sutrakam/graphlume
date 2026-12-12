package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/bench"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// sweepCorpus is one benchmark case file and the tree its cases are written
// against, both in this repository.
type sweepCorpus struct {
	cases string
	root  string
}

// sweepCorpora are the bench case files fixtures/bench holds: payment.yml
// over the bundled payment fixture, self.yml over GraphLume's own source.
var sweepCorpora = []sweepCorpus{
	{cases: "../../fixtures/bench/payment.yml", root: "../../fixtures/payment-platform"},
	{cases: "../../fixtures/bench/self.yml", root: "../.."},
}

// TestContextDefaultsSweep measures context's recall at each budget, view and
// confidence floor, and the share of pack's sections that fit each budget,
// through the real tools, over the bench cases in
// fixtures/bench, and logs the table the defaults were chosen from. It
// indexes this repository in memory, which takes minutes, so it runs only
// with GRAPHLUME_CONTEXT_SWEEP=1. Nothing is downloaded and no index outside
// the test is opened.
func TestContextDefaultsSweep(t *testing.T) {
	if os.Getenv("GRAPHLUME_CONTEXT_SWEEP") != "1" {
		t.Skip("set GRAPHLUME_CONTEXT_SWEEP=1 to run the context defaults sweep")
	}
	budgets := []int{1000, 2000, 3000, 4000, 6000, 8000}
	floors := []string{"low", "medium", "high"}
	views := []string{"", "bodies"}
	packBudgets := []int{500, 1000, 1500, 2000, 3000, 4000}
	type cell struct {
		found, expected, tokens, calls int
	}
	table := map[string]*cell{}
	key := func(view, floor string, budget int) string { return fmt.Sprintf("%s|%s|%d", view, floor, budget) }

	for _, corpus := range sweepCorpora {
		src, err := os.ReadFile(corpus.cases)
		if err != nil {
			t.Fatal(err)
		}
		cases, err := bench.LoadCases(src)
		if err != nil {
			t.Fatal(err)
		}
		sess, door := sweepSession(t, corpus.root)
		for _, c := range cases {
			// pack, given the case's expected names as its symbols: the share
			// of the sections it found that fit the budget.
			for _, floor := range floors {
				for _, b := range packBudgets {
					res := callTool(t, door, "graphlume", map[string]any{"action": "pack", "symbols": c.Expect,
						"budget": b, "min_confidence": floor})
					if res.IsError {
						t.Fatalf("pack %s at %d/%s: %s", c.ID, b, floor, resultText(res))
					}
					k := key("pack", floor, b)
					if table[k] == nil {
						table[k] = &cell{}
					}
					for _, n := range structured(t, res.StructuredContent).Notes {
						var part string
						var in, cut int
						if i := strings.LastIndex(n, ": "); i > 0 {
							part = n[:i]
							if _, err := fmt.Sscanf(n[i+2:], "%d included, %d cut", &in, &cut); err != nil {
								continue
							}
						}
						if part != "" {
							table[k].found += in
							table[k].expected += in + cut
						}
					}
					table[k].tokens += (len(resultText(res)) + 3) / 4
					table[k].calls++
				}
			}
			for _, view := range views {
				for _, floor := range floors {
					for _, b := range budgets {
						args := map[string]any{"task": c.Task, "max_tokens": b, "min_confidence": floor, "fresh": true}
						if view != "" {
							args["view"] = view
						}
						res := callTool(t, sess, "context", args)
						text := resultText(res)
						if res.IsError {
							t.Fatalf("%s at %d/%s: %s", c.ID, b, floor, text)
						}
						r := structured(t, res.StructuredContent)
						var pack devctx.Pack
						for _, it := range r.Items {
							pack.Items = append(pack.Items, devctx.Item{Kind: it.Kind, Name: it.Name, FQN: it.FQN, Path: it.Path})
						}
						score := bench.Score(bench.Case{ID: c.ID, Task: c.Task, Expect: c.Expect}, pack)
						k := key(view, floor, b)
						if table[k] == nil {
							table[k] = &cell{}
						}
						table[k].found += len(score.Found)
						table[k].expected += len(c.Expect)
						table[k].tokens += (len(text) + 3) / 4
						table[k].calls++
					}
				}
			}
		}
	}

	var out strings.Builder
	out.WriteString("view    floor   budget  recall  mean_answer_tokens\n")
	for _, view := range views {
		v := view
		if v == "" {
			v = "lines"
		}
		for _, floor := range floors {
			for _, b := range budgets {
				c := table[key(view, floor, b)]
				fmt.Fprintf(&out, "%-7s %-7s %6d  %5.1f%%  %d\n", v, floor, b,
					100*float64(c.found)/float64(c.expected), c.tokens/c.calls)
			}
		}
	}
	out.WriteString("\npack (line ranges)  floor   budget  sections_kept  mean_answer_tokens\n")
	for _, floor := range floors {
		for _, b := range packBudgets {
			c := table[key("pack", floor, b)]
			fmt.Fprintf(&out, "pack                %-7s %6d  %5.1f%%  %d\n", floor, b,
				100*float64(c.found)/float64(max(c.expected, 1)), c.tokens/c.calls)
		}
	}
	t.Log("\n" + out.String())
	if p := os.Getenv("GRAPHLUME_CONTEXT_SWEEP_OUT"); p != "" {
		if err := os.WriteFile(p, []byte(out.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// sweepSession indexes root in memory, resolves it, and connects a client to
// a full-profile server over that index and one to a compact-profile server,
// whose front door has the pack action.
func sweepSession(t *testing.T, root string) (full, door *sdk.ClientSession) {
	t.Helper()
	ctx := context.Background()
	abs, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cfg := config.Defaults()
	cfg.RepoRoot = abs
	cfg.ProjectName = "sweep"
	walker, err := fs.NewWalker(abs, cfg)
	if err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	sink := pipeline.NewRegistrySink(w)
	if _, err := pipeline.NewRunner(walker, pipeline.Options{Workers: 4}).Run(ctx, sink); err != nil {
		t.Fatal(err)
	}
	if err := sink.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pipeline.Resolve(ctx, reg, run.ID, pipeline.ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	connect := func(profile config.MCPProfile) *sdk.ClientSession {
		c := cfg
		c.MCPProfile = profile
		srv, err := New(Deps{Registry: reg, Graph: graph.New(db), Config: c})
		if err != nil {
			t.Fatal(err)
		}
		clientT, serverT := sdk.NewInMemoryTransports()
		go func() { _ = srv.Run(context.Background(), serverT) }()
		sess, err := sdk.NewClient(&sdk.Implementation{Name: "sweep", Version: "1"}, nil).Connect(ctx, clientT, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sess.Close() })
		return sess
	}
	return connect(config.MCPFull), connect(config.MCPCompact)
}
