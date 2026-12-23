package mcp

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// runReadServer is contractServer's seeded full-profile server with a counter
// on every read of the committed run.
func runReadServer(t *testing.T) (*sdk.ClientSession, *atomic.Int64) {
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
	seedContract(ctx, reg, run.ID)
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.ProjectName = "testproj"
	cfg.RepoRoot = writeContractRepo(t)
	cfg.MCPProfile = config.MCPFull
	srv, err := New(Deps{
		Registry:    reg,
		Graph:       graph.New(db),
		Config:      cfg,
		Estate:      newFakeEstate(),
		Indexer:     func(context.Context, func(int, int)) error { return nil },
		Reports:     contractReports{},
		HookPreTool: func(context.Context, HookInput) []byte { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	reads := new(atomic.Int64)
	srv.onRunRead = func() { reads.Add(1) }
	return connectTo(t, srv), reads
}

// One tool call reads the committed run at most once: each read is three
// store queries, and the call already answers from one snapshot of the index.
// This is the C4 measurement (go test -v prints every tool's count) and,
// after it, the guard.
func TestCurrentRunIsReadAtMostOncePerToolCall(t *testing.T) {
	sess, reads := runReadServer(t)
	listed := listedTools(t, sess)
	cases := contractToolCases()
	var over []string
	for _, name := range sortedKeys(cases) {
		if listed[name] == nil {
			continue
		}
		before := reads.Load()
		if _, text, err := contractCall(sess, name, cases[name].args); err != nil {
			t.Errorf("%s: %v (%s)", name, err, text)
			continue
		}
		n := reads.Load() - before
		t.Logf("%-16s run reads: %d", name, n)
		if n > 1 {
			over = append(over, fmt.Sprintf("%s=%d", name, n))
		}
	}
	if len(over) > 0 {
		t.Errorf("tool calls that read the committed run more than once: %v", over)
	}
}

// Every call reads the run again: a run cached across calls would answer from
// an index state a commit has since replaced.
func TestEveryCallReadsTheRunAfresh(t *testing.T) {
	sess, reads := runReadServer(t)
	for i := 1; i <= 2; i++ {
		before := reads.Load()
		if _, text, err := contractCall(sess, "overview", map[string]any{}); err != nil {
			t.Fatalf("overview: %v (%s)", err, text)
		}
		if reads.Load() == before {
			t.Errorf("overview call %d read no run", i)
		}
	}
}
