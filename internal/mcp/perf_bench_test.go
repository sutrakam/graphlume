package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/taint"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// largeIndex is captest's 100,000-symbol index with what the agent-facing
// paths read on a real repository: 2,700 routes bound to handlers (the order
// of a 17,700-file service estate), a SQL sink that every 50th function
// calls, and stored text for every file so the full-text lookups have
// something to search. It is built once per test binary and only read.
type largeIndex struct {
	deps  Deps
	runID int64
	info  captest.SyntheticInfo
}

var (
	largeOnce  sync.Once
	largeShare largeIndex
)

func loadLargeIndex(b *testing.B) largeIndex {
	b.Helper()
	largeOnce.Do(func() {
		spec := captest.DefaultSyntheticSpec()
		spec.Entries, spec.SinkEvery, spec.HandlerFile = 2_700, 50, true
		spec.TextFiles, spec.TextLines = spec.Files, 40
		deps, runID, info := captest.BuildSynthetic(b, spec)
		reg, ok := deps.Registry.(*registry.Registry)
		if !ok {
			b.Fatal("the synthetic fixture did not return the real registry")
		}
		g, ok := deps.Graph.(*graph.Graph)
		if !ok {
			b.Fatal("the synthetic fixture did not return the real graph")
		}
		largeShare = largeIndex{deps: Deps{Registry: reg, Graph: g}, runID: runID, info: info}
	})
	if largeShare.deps.Registry == nil {
		b.Fatal("the large synthetic index failed to build in an earlier benchmark")
	}
	return largeShare
}

// benchServer starts a full-profile server over the large index with cfg
// and returns it with a connected client session.
func benchServer(b *testing.B, cfg config.Config) (*Server, *sdk.ClientSession, int64) {
	b.Helper()
	li := loadLargeIndex(b)
	cfg.ProjectName = "bench"
	cfg.MCPProfile = config.MCPFull
	deps := li.deps
	deps.Config = cfg
	srv, err := New(deps)
	if err != nil {
		b.Fatal(err)
	}
	clientT, serverT := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(context.Background(), serverT) }()
	client := sdk.NewClient(&sdk.Implementation{Name: "bench", Version: "1"}, nil)
	sess, err := client.Connect(context.Background(), clientT, nil)
	if err != nil {
		b.Fatalf("connect: %v", err)
	}
	b.Cleanup(func() { _ = sess.Close() })
	return srv, sess, li.runID
}

// BenchmarkTaintDiffScoped is what a taint call costs right after an edit:
// the analysis is cached by index state, which an edit changes, so the call
// after one always walks.
//
// diff_scoped is the default after an edit: here the edit is to a handler's
// file (captest.SyntheticHandlerFile), so the walk starts only from the one
// entry point that reaches it and reads only what that reaches.
// diff_reaching_most edits two ordinary files of the random graph, whose
// callers within 8 hops are most of the index, so the walk is the whole
// index's. whole_index is scope 'full': every entry point, up to 1,000.
// entries/op is how many entry points each walked.
func BenchmarkTaintDiffScoped(b *testing.B) {
	srv, _, runID := benchServer(b, config.Defaults())
	for _, tc := range []struct {
		name  string
		scope taint.Scope
	}{
		{"diff_scoped", taint.Scope{Changed: []string{captest.SyntheticHandlerFile}}},
		{"diff_reaching_most", taint.Scope{Changed: []string{"pkg0/file1.go", "pkg52/file523.go"}}},
		{"whole_index", taint.Scope{}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			var rep taint.Report
			for i := 0; i < b.N; i++ {
				var fail *sdk.CallToolResult
				rep, fail = srv.analyzeTaint(context.Background(), nil, runID, taintArgs{}, tc.scope)
				if fail != nil {
					b.Fatalf("taint failed: %v", fail.Content)
				}
				if rep.Sources == 0 || len(rep.Findings) == 0 {
					b.Fatalf("walked %d entry points and found %d paths; the fixture has both", rep.Sources, len(rep.Findings))
				}
			}
			b.ReportMetric(float64(rep.Sources), "entries/op")
			b.Logf("%s: scope %s, %d entry points, %d findings, %d definitions visited", tc.name, rep.Scope, rep.Sources, len(rep.Findings), rep.VisitedStates)
		})
	}
}

// groundingPrompts are the shapes an agent's prompt takes, naming
// definitions and routes that exist in the large index.
func groundingPrompts(n int) []string {
	shapes := []string{
		"fix the bug in sym%d when the input is empty", "add retry with backoff to sym%d",
		"why does GET /r%d return 500 for some users", "rename sym%d to something clearer and update callers",
		"add unit tests for sym%d", "make GET /r%d paginate its results", "refactor sym%d to remove duplication",
		"add logging around sym%d for slow requests", "explain how sym%d works", "improve error handling in sym%d",
	}
	out := make([]string, n)
	for i := range out {
		shape := shapes[i%len(shapes)]
		id := (i*7919)%99_000 + 1
		if strings.Contains(shape, "/r%d") {
			id = (i*31)%2_700 + 1
		}
		out[i] = fmt.Sprintf(shape, id)
	}
	return out
}

// BenchmarkPromptGroundingWarm is the prompt tool on a warm server, the
// way a prompt hook calls it, over 200 prompts. default_timeout is the
// shipped configuration (200 ms), which caps a call and falls back
// ungrounded; widest_timeout allows the 5 s maximum, so the time reported is
// the lookup's own. grounded/op is the share of prompts grounded; PLAN §6.4
// sets warm p95 at 250 ms.
func BenchmarkPromptGroundingWarm(b *testing.B) {
	prompts := groundingPrompts(200)
	for _, tc := range []struct {
		name      string
		timeoutMS int
	}{{"default_timeout", 0}, {"widest_timeout", 5000}} {
		b.Run(tc.name, func(b *testing.B) {
			cfg := config.Defaults()
			cfg.PromptGrounding.Enabled = true
			if tc.timeoutMS > 0 {
				cfg.PromptGrounding.TimeoutMS = tc.timeoutMS
			}
			_, sess, _ := benchServer(b, cfg)
			ground := func(task string) bool {
				res, err := sess.CallTool(context.Background(), &sdk.CallToolParams{Name: "prompt", Arguments: map[string]any{"task": task}})
				if err != nil {
					b.Fatalf("prompt: %v", err)
				}
				if res.IsError {
					b.Fatalf("prompt failed: %s", resultText(res))
				}
				raw, _ := json.Marshal(res.StructuredContent)
				var r Response
				if err := json.Unmarshal(raw, &r); err != nil {
					b.Fatal(err)
				}
				return !strings.HasPrefix(r.Summary, "Prompt returned unmodified")
			}
			for _, p := range prompts[:20] {
				ground(p) // warm the catalogue and the statement cache
			}
			grounded := 0
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if ground(prompts[i%len(prompts)]) {
					grounded++
				}
			}
			b.ReportMetric(float64(grounded)/float64(b.N), "grounded/op")
		})
	}
}
