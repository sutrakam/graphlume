package mcp

import (
	"context"
	"testing"
)

// The stamp that tells the server's caches which index state they serve
// follows the run's write position, not its times: a pass that found nothing
// to change stamps the times (registry.MarkUpdated) and leaves the mutation
// sequence alone, and must not drop the symbol index. The times an answer
// reports still follow the run.
func TestRunStampIgnoresAPassThatChangedNothing(t *testing.T) {
	ctx := context.Background()
	srv := newHandoffServer(t)
	reg := srv.deps.Registry
	stamp := func() string {
		t.Helper()
		if _, _, err := srv.currentRun(ctx); err != nil {
			t.Fatal(err)
		}
		s, _ := srv.runStamp.Load().(string)
		if s == "" {
			t.Fatal("no run stamp after reading the run")
		}
		return s
	}
	runID, _, err := srv.currentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before := stamp()

	run, err := reg.Run(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	anchor := run.StartedUnix + 3600
	if err := reg.MarkUpdated(ctx, runID, anchor); err != nil {
		t.Fatal(err)
	}
	if got := stamp(); got != before {
		t.Errorf("the stamp moved from %q to %q when a pass only stamped the run's times", before, got)
	}
	srv.runMetaMu.Lock()
	meta := srv.runMeta[runID]
	srv.runMetaMu.Unlock()
	if meta.startedUnix != anchor {
		t.Errorf("the server remembers the run as started at %d, want the stamped %d", meta.startedUnix, anchor)
	}

	reg.MarkMutated(ctx, runID)
	if got := stamp(); got == before {
		t.Errorf("the stamp stayed %q across a write to the run", got)
	}
}
