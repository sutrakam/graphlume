package mcp

import (
	"context"
	"fmt"
	"sync/atomic"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// levelProgress returns a callback that reports a graph walk as
// notifications/progress when the client sent a progressToken, and nil when it
// did not, so a client that did not ask pays nothing. A failed send is
// dropped: progress is advisory and must never fail the answer.
func levelProgress(ctx context.Context, req *sdk.CallToolRequest, what string) func(depth, nodes int) {
	return progressSender(ctx, req, func(depth, nodes int) string {
		return fmt.Sprintf("%s: depth %d, %d symbol(s) so far", what, depth, nodes)
	})
}

// stepProgress is levelProgress for work that is not a walk over symbols: the
// message names the step and the unit counted.
func stepProgress(ctx context.Context, req *sdk.CallToolRequest, what, unit string) func(step, n int) {
	return progressSender(ctx, req, func(step, n int) string {
		return fmt.Sprintf("%s: step %d, %d %s so far", what, step, n, unit)
	})
}

// progressSender sends one notification per call. The progress value is the
// count of calls, so it only ever rises even when one tool makes several
// walks whose own depths start over, as the protocol requires.
func progressSender(ctx context.Context, req *sdk.CallToolRequest, msg func(a, b int) string) func(a, b int) {
	if req == nil || req.Session == nil || req.Params == nil {
		return nil
	}
	token := req.Params.GetProgressToken()
	if token == nil {
		return nil
	}
	var sent atomic.Int64
	return func(a, b int) {
		_ = req.Session.NotifyProgress(ctx, &sdk.ProgressNotificationParams{
			ProgressToken: token,
			Progress:      float64(sent.Add(1)),
			Message:       msg(a, b),
		})
	}
}
