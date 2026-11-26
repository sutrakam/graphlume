package mcp

import (
	"context"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// When the server's own per-call deadline expires, the answer is a timeout:
// a failure to report, not "cancelled by the caller", whose hint tells the
// agent to ignore it. A caller's own cancellation stays "cancelled".
func TestServerDeadlineIsATimeoutNotACancellation(t *testing.T) {
	srv := newHandoffServer(t)
	old := defaultToolTimeout
	defaultToolTimeout = 50 * time.Millisecond
	t.Cleanup(func() { defaultToolTimeout = old })

	slow := func(ctx context.Context, _ string, _ sdk.Request) (sdk.Result, error) {
		<-ctx.Done()
		res, _, _ := failFrom(ctx.Err(), "read the committed index: %v", ctx.Err())
		return res, nil
	}
	h := srv.usageMiddleware(slow)
	req := &sdk.CallToolRequest{Params: &sdk.CallToolParamsRaw{Name: "callers"}}

	res, err := h(context.Background(), methodCallTool, req)
	if err != nil {
		t.Fatal(err)
	}
	text := res.(*sdk.CallToolResult).Content[0].(*sdk.TextContent).Text
	if !strings.Contains(text, "error_code: timeout") || strings.Contains(text, "not a failure") {
		t.Fatalf("server deadline reported as:\n%s", text)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	res, err = h(ctx, methodCallTool, req)
	if err != nil {
		t.Fatal(err)
	}
	if text := res.(*sdk.CallToolResult).Content[0].(*sdk.TextContent).Text; !strings.Contains(text, "error_code: cancelled") {
		t.Fatalf("a caller's own deadline must stay cancelled:\n%s", text)
	}
}
