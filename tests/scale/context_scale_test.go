package scale

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/capability/captest"
	"github.com/sutrakam/graphlume/internal/cli"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/graph"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// The audit's blocker (B-1): on an index with about a million references the
// MCP context tool ran 60 s and then said the symbol had "no references at
// all"; status took 3.4 s. This builds an index of that shape on disk, at the
// size -scale.symbols asks (5,000 by default, so it runs in every go test),
// with 3.5 unresolved call references per symbol spread through the files,
// and times the two answers a session starts with:
//
//	GRAPHLUME_SCALE_SYMBOLS=300000 go test ./tests/scale/ -run TestContextAndStatusStayWithinBudgetOnALargeIndex -v -timeout 50m
//
// At 300,000 symbols that is 1,050,000 symbol_references, and the budgets come
// to 9.9 s for context and 2.5 s for status. The status budget is a ceiling
// that catches a slowdown, not the goal: the target is 2.0 s (plan 2), and on
// 2026-12-01 status measured 2.16-2.24 s here (the working-tree walk,
// CompilerCoverage and the scope breakdown are real work, already concurrent).
func TestContextAndStatusStayWithinBudgetOnALargeIndex(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	ctx := context.Background()
	n := *flagSymbols
	files := max(n/100, 50)
	root := t.TempDir()
	dbPath := filepath.Join(root, ".graphlume", "index.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
		t.Fatal(err)
	}
	deps, _, info := captest.BuildSynthetic(t, captest.SyntheticSpec{
		Symbols: n, LocalFan: 4, Hubs: max(n/1_000, 5), HubFan: max(min(n/100, 1_000), 50), TestEvery: 20, Files: files,
		Refs:            captest.Refs{Resolved: n * 4 / 10, Ambiguous: n / 200, Unresolved: n / 20},
		CallRefsPerFile: n * 7 / 2 / files,
		Path:            dbPath,
	})
	t.Logf("%d symbols, %d edges, %d call references inside definitions", info.Symbols, info.Edges, info.CallRefs)

	// A run as graphlume index leaves it, so status reads it as a real one.
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE index_runs SET finished_unix = started_unix + 1, accuracy_mode = 'fast'`); err != nil {
		t.Fatal(err)
	}
	// graphlume index, resolve and every refresh end by storing the run's
	// figures; without them each answer counts every reference of the run.
	if err := registry.New(db).RefreshRunStats(ctx, 1); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	cfg := config.Defaults()
	cfg.ProjectName, cfg.RepoRoot, cfg.MCPProfile = "scale", root, config.MCPFull
	srv, err := devmcp.New(devmcp.Deps{
		Registry: deps.Registry.(*registry.Registry), Graph: deps.Graph.(*graph.Graph),
		Config: cfg, Judgeable: func(string) bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := srv.NewInvoker(ctx, "scale")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inv.Close() }()

	payload, _ := json.Marshal(map[string]any{"task": "change how " + info.TargetHubName + " validates its input"})
	var text string
	m := measure(func() {
		res, err := inv.Call(ctx, "context", payload)
		if err != nil {
			t.Errorf("context: %v", err)
			return
		}
		text = res.Text
	})
	// Cold: the first call is the one a session makes, and B-1 was a cold 60 s.
	requireWithin(t, "MCP context, cold", m, budget{fixed: 1500 * time.Millisecond, perUnit: 28 * time.Microsecond}, info.Symbols)
	for _, wrong := range []string{"recorded no references at all", "timed out"} {
		if strings.Contains(text, wrong) {
			t.Errorf("context answered %q on a large index:\n%s", wrong, firstLines(text, 12))
		}
	}

	var out bytes.Buffer
	// status starts git, whose start-up time is the machine's, not the
	// index's: on a loaded machine one run can wait for a core. The fastest
	// of three runs is what status costs; a cost that changed shape shows in
	// every run.
	m = measureBest(3, func() {
		out.Reset()
		cmd := cli.NewRoot()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"--project", root, "status"})
		if err := cmd.ExecuteContext(ctx); err != nil {
			t.Errorf("status: %v\n%s", err, out.String())
		}
	})
	requireWithin(t, "graphlume status", m, budget{fixed: 500 * time.Millisecond, perUnit: 6667 * time.Nanosecond}, info.Symbols)
	if !strings.Contains(strings.ToLower(out.String()), "symbols") {
		t.Errorf("status printed no counts:\n%s", out.String())
	}
}
