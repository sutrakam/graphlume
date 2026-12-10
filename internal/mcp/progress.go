package mcp

import (
	"context"
	"fmt"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// levelProgress returns a callback that reports a graph walk as
// notifications/progress when the client sent a progressToken, and nil when it
// did not, so a client that did not ask pays nothing. A failed send is
// dropped: progress is advisory and must never fail the answer.
func levelProgress(ctx context.Context, req *sdk.CallToolRequest, what string) func(depth, nodes int) {
	if req == nil || req.Session == nil || req.Params == nil {
		return nil
	}
	token := req.Params.GetProgressToken()
	if token == nil {
		return nil
	}
	return func(depth, nodes int) {
		_ = req.Session.NotifyProgress(ctx, &sdk.ProgressNotificationParams{
			ProgressToken: token,
			Progress:      float64(depth),
			Message:       fmt.Sprintf("%s: depth %d, %d symbol(s) so far", what, depth, nodes),
		})
	}
}
