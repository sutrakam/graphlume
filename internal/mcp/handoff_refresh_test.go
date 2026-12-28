package mcp

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// blockingRefresher is an edit check that takes as long as the test likes:
// Refresh returns only once release is closed.
type blockingRefresher struct {
	release   chan struct{}
	refreshes atomic.Int32
}

func (b *blockingRefresher) Refresh(ctx context.Context) RefreshOutcome {
	b.refreshes.Add(1)
	select {
	case <-b.release:
	case <-ctx.Done():
	}
	return RefreshOutcome{}
}

// TestHandoffDoesNotWaitForTheEditRefresh: on a large repository the edit
// check re-indexed one edited file in 7-13 s, and handoff waited for it on
// every call after an edit, so its p95 was a minute. handoff reads the
// working tree itself and maps each file on the side the index holds, so it
// answers without the check.
func TestHandoffDoesNotWaitForTheEditRefresh(t *testing.T) {
	parallelTest(t)
	r := &blockingRefresher{release: make(chan struct{})}
	t.Cleanup(func() { close(r.release) })
	sess := connectTo(t, newHandoffServerWith(t, r))

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := sess.CallTool(ctx, &sdk.CallToolParams{Name: "handoff", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("handoff waited for the edit check: %v", err)
	}
	if res.IsError {
		t.Fatalf("handoff failed: %s", resultText(res))
	}
	if n := r.refreshes.Load(); n != 0 {
		t.Fatalf("handoff ran the edit check on its request path %d time(s)", n)
	}
}

// TestHandoffSaysWhenTheIndexIsBehind: a changed file the index still holds
// as committed is mapped on the base's lines, and the capsule says the index
// is behind and what catches it up, without running the check itself. An
// index already holding every edit has nothing to say.
func TestHandoffSaysWhenTheIndexIsBehind(t *testing.T) {
	parallelTest(t)
	r := &blockingRefresher{release: make(chan struct{})}
	t.Cleanup(func() { close(r.release) })
	srv := newHandoffServerWith(t, r)
	g := fakeGit(map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}, editMiddle, nil)

	c, text := runHandoff(t, srv, handoffArgs{}, g)
	if c.LineMapping != mappingAligned || len(c.ChangedSymbols) != 1 || c.ChangedSymbols[0].Name != "middle" {
		t.Fatalf("mapping %q, changed %+v", c.LineMapping, c.ChangedSymbols)
	}
	if !strings.Contains(text, "does not hold the working tree's content of 1 changed file(s)") {
		t.Fatalf("the capsule must say the index is behind:\n%s", text)
	}
	if n := r.refreshes.Load(); n != 0 {
		t.Fatalf("handoff ran the edit check %d time(s)", n)
	}

	// The index holds the working tree's svc/flow.go: nothing to say.
	g.baseHashes = func(context.Context, string, string, []string) (map[string][]string, error) {
		return map[string][]string{"svc/flow.go": {"committed"}}, nil
	}
	g.worktreeHashes = func(string, []string) map[string]string { return map[string]string{"svc/flow.go": "c1"} }
	c, text = runHandoff(t, srv, handoffArgs{}, g)
	if c.LineMapping != mappingWorkingTree || strings.Contains(text, "does not hold the working tree's content") {
		t.Fatalf("an index holding every edit was called behind: mapping %q\n%s", c.LineMapping, text)
	}
}

// TestPromptDoesNotWaitForTheEditRefresh: prompt grounding has a 200 ms
// budget, and the edit check ran ahead of it, outside the budget: a stat
// walk of 0.15-0.6 s every few seconds on a 17,700-file repository (p95
// 248-393 ms against the 250 ms target), and 7-13 s whenever it re-indexed
// an edited file. Grounding is a hint read from the index as it stands, so
// it answers without the check.
func TestPromptDoesNotWaitForTheEditRefresh(t *testing.T) {
	parallelTest(t)
	r := &blockingRefresher{release: make(chan struct{})}
	t.Cleanup(func() { close(r.release) })
	sess := connectTo(t, newHandoffServerWith(t, r))

	// The refresher never answers, so a prompt that waits for it waits for all
	// of this; the length only has to outlast a busy machine.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := sess.CallTool(ctx, &sdk.CallToolParams{Name: "prompt", Arguments: map[string]any{"task": "fix middle"}})
	if err != nil {
		t.Fatalf("prompt waited for the edit check: %v", err)
	}
	if res.IsError {
		t.Fatalf("prompt failed: %s", resultText(res))
	}
	if n := r.refreshes.Load(); n != 0 {
		t.Fatalf("prompt ran the edit check on its request path %d time(s)", n)
	}
}
