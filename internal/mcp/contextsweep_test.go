package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/bench"
	"github.com/sutrakam/graphlume/internal/config"
	devctx "github.com/sutrakam/graphlume/internal/context"
	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// sweepCorpus is one benchmark case file and the tree its cases are written
// against, both in this repository.
type sweepCorpus struct {
	name  string
	cases string
	root  string
}

// sweepCorpora are the bench case files fixtures/bench holds: payment.yml
// over the bundled payment fixture, self.yml over GraphLume's own source.
var sweepCorpora = []sweepCorpus{
	{name: "payment", cases: "../../fixtures/bench/payment.yml", root: "../../fixtures/payment-platform"},
	{name: "self", cases: "../../fixtures/bench/self.yml", root: "../.."},
}

// TestContextDefaultsSweep measures context's recall at each budget, view and
// confidence floor, and the share of pack's sections that fit each budget,
// through the real tools, over the bench cases in
// fixtures/bench, and logs the table the defaults were chosen from. It
// indexes this repository in memory, which takes minutes, so it runs only
// with GRAPHLUME_CONTEXT_SWEEP=1. Nothing is downloaded and no index outside
// the test is opened.
func TestContextDefaultsSweep(t *testing.T) {
	parallelTest(t)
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
	// Each cell is counted per corpus and over both ("all").
	key := func(corpus, view, floor string, budget int) string {
		return fmt.Sprintf("%s|%s|%s|%d", corpus, view, floor, budget)
	}
	add := func(corpus, view, floor string, budget, found, expected, tokens int) {
		for _, c := range []string{corpus, "all"} {
			k := key(c, view, floor, budget)
			if table[k] == nil {
				table[k] = &cell{}
			}
			table[k].found += found
			table[k].expected += expected
			table[k].tokens += tokens
			table[k].calls++
		}
	}

	for _, corpus := range sweepCorpora {
		src, err := os.ReadFile(corpus.cases)
		if err != nil {
			t.Fatal(err)
		}
		cases, err := bench.LoadCases(src)
		if err != nil {
			t.Fatal(err)
		}
		reg, g, run, cfg := sweepIndex(t, corpus.root)
		sess, door := sweepConnect(t, reg, g, cfg)
		for _, c := range cases {
			// The engine's whole pack at the case's own budget, the way
			// 'graphlume bench' scores it, for comparison with the first
			// page an agent reads.
			eb := devctx.DefaultBudget()
			if c.MaxTokens > 0 {
				eb.MaxTokensEstimate = c.MaxTokens
			}
			whole, err := devctx.NewAssembler().Assemble(context.Background(), reg, g, run, devctx.Request{Task: c.Task, Budget: eb})
			if err != nil {
				t.Fatal(err)
			}
			ws := bench.Score(c, whole)
			add(corpus.name, "engine", "all", 0, len(ws.Found), len(c.Expect), whole.TokenEstimate)
			t.Logf("%s/%s: engine found %v, missing %v", corpus.name, c.ID, ws.Found, ws.Missing)
			// pack, given the case's expected names as its symbols: the share
			// of the sections it found that fit the budget.
			for _, floor := range floors {
				for _, b := range packBudgets {
					res := callTool(t, door, "graphlume", map[string]any{"action": "pack", "symbols": c.Expect,
						"budget": b, "min_confidence": floor})
					if res.IsError {
						t.Fatalf("pack %s at %d/%s: %s", c.ID, b, floor, resultText(res))
					}
					in, total := 0, 0
					for _, n := range structured(t, res.StructuredContent).Notes {
						var a, cut int
						i := strings.LastIndex(n, ": ")
						if i <= 0 {
							continue
						}
						if _, err := fmt.Sscanf(n[i+2:], "%d included, %d cut", &a, &cut); err != nil {
							continue
						}
						in += a
						total += a + cut
					}
					add(corpus.name, "pack", floor, b, in, total, (len(resultText(res))+3)/4)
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
						add(corpus.name, view, floor, b, len(score.Found), len(c.Expect), (len(text)+3)/4)
					}
				}
			}
		}
	}

	pct := func(c *cell) string {
		if c == nil || c.expected == 0 {
			return "    -"
		}
		return fmt.Sprintf("%5.1f%%", 100*float64(c.found)/float64(c.expected))
	}
	var out strings.Builder
	out.WriteString("context, first page:  recall payment / self / all, mean answer tokens (all)\n")
	out.WriteString("view    floor   budget  payment   self     all     tokens\n")
	for _, view := range views {
		v := view
		if v == "" {
			v = "lines"
		}
		for _, floor := range floors {
			for _, b := range budgets {
				all := table[key("all", view, floor, b)]
				fmt.Fprintf(&out, "%-7s %-7s %6d  %s  %s  %s  %d\n", v, floor, b,
					pct(table[key("payment", view, floor, b)]), pct(table[key("self", view, floor, b)]), pct(all), all.tokens/all.calls)
			}
		}
	}
	fmt.Fprintf(&out, "engine whole pack at each case's max_tokens: payment %s  self %s  all %s\n",
		pct(table[key("payment", "engine", "all", 0)]), pct(table[key("self", "engine", "all", 0)]), pct(table[key("all", "engine", "all", 0)]))
	out.WriteString("\npack (line ranges): sections kept payment / self / all, mean answer tokens (all)\n")
	for _, floor := range floors {
		for _, b := range packBudgets {
			all := table[key("all", "pack", floor, b)]
			fmt.Fprintf(&out, "pack    %-7s %6d  %s  %s  %s  %d\n", floor, b,
				pct(table[key("payment", "pack", floor, b)]), pct(table[key("self", "pack", floor, b)]), pct(all), all.tokens/all.calls)
		}
	}
	t.Log("\n" + out.String())
	if p := os.Getenv("GRAPHLUME_CONTEXT_SWEEP_OUT"); p != "" {
		if err := os.WriteFile(p, []byte(out.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// sweepIndex indexes root in memory and resolves it, as the indexer does.
func sweepIndex(t *testing.T, root string) (*registry.Registry, *graph.Graph, int64, config.Config) {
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
	return reg, graph.New(db), run.ID, cfg
}

// sweepConnect connects a client to a full-profile server over the index and
// one to a compact-profile server, whose front door has the pack action.
func sweepConnect(t *testing.T, reg *registry.Registry, g *graph.Graph, cfg config.Config) (full, door *sdk.ClientSession) {
	t.Helper()
	ctx := context.Background()
	connect := func(profile config.MCPProfile) *sdk.ClientSession {
		c := cfg
		c.MCPProfile = profile
		c.MCPStructuredContent = true // callers read the envelope from the front door too
		srv, err := New(Deps{Registry: reg, Graph: g, Config: c})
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
