package mcp

import (
	"context"
	"sync"
)

// runMemo is one tool call's read of the committed run. A call answers from
// one snapshot of the index (see addTool), so its several currentRun calls
// would read the same row three queries at a time; the memo reads it once.
// It lives exactly as long as the call's context: never across calls, never
// on a timer, because the run's freshness stamp is what tells a call that the
// index moved.
type runMemo struct {
	once   sync.Once
	id     int64
	status string
	err    error
}

type runMemoKey struct{}

// withRunMemo returns ctx carrying a new, empty memo for one tool call. A
// nested call (CallDirect from inside a tool) gets its own: it runs its own
// refresh and snapshot, so it must read for itself.
func withRunMemo(ctx context.Context) context.Context {
	return context.WithValue(ctx, runMemoKey{}, &runMemo{})
}
