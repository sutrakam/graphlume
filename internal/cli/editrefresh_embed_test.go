package cli

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// TestEmbedIsQueuedNotWaitedFor: requests coalesce into one pending run, and
// requestEmbed returns before the embedding work starts.
func TestEmbedIsQueuedNotWaitedFor(t *testing.T) {
	parallelTest(t)
	r, _ := newTestRefresher(t)
	var runs atomic.Int32
	release := make(chan struct{})
	r.embedHook = func(context.Context, int64) { runs.Add(1); <-release }
	start := time.Now()
	for i := 0; i < 5; i++ {
		r.requestEmbed(7)
	}
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("requestEmbed blocked for %v", d)
	}
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for runs.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	r.Close()
	if got := runs.Load(); got < 1 || got > 2 {
		t.Errorf("embedding ran %d times for 5 requests, want 1 or 2", got)
	}
}
