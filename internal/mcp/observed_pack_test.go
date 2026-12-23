package mcp

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// TestContextPackReadsTheObservedProfile pins that the MCP context pack ranks
// by the observed profile, as the CLI's context does, so one question gets
// one pack over either.
func TestContextPackReadsTheObservedProfile(t *testing.T) {
	parallelTest(t)
	var asked atomic.Int32
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact), func(d *Deps) {
		d.Observed = func(context.Context, int64) map[int64]float64 {
			asked.Add(1)
			return nil
		}
	})
	callTool(t, fs.sess, "graphlume", map[string]any{"action": "context", "query": "change how the entry point adds numbers"})
	if asked.Load() == 0 {
		t.Fatal("the context pack did not read the observed profile")
	}
	if observedKey(map[int64]float64{1: 2}) == observedKey(map[int64]float64{1: 3}) {
		t.Error("two different profiles share a pack cache key")
	}
}
