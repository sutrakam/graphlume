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

// TestToolTimeoutNotReportedAsCancelled: a call the caller did not cancel
// never answers "cancelled by the caller", whose hint says it is not a
// failure. A deadline the server set expired: its own per-call limit, or a
// budget a tool sets inside itself (handoff bounds its git reads), and the
// answer is a timeout naming the remedy. The handler may report it through
// failFrom, or as a bare error the SDK wraps without an error code.
func TestToolTimeoutNotReportedAsCancelled(t *testing.T) {
	srv := newHandoffServer(t)
	old := defaultToolTimeout
	defaultToolTimeout = 50 * time.Millisecond
	t.Cleanup(func() { defaultToolTimeout = old })
	req := &sdk.CallToolRequest{Params: &sdk.CallToolParamsRaw{Name: "handoff"}}

	ownBudget := func(ctx context.Context, _ string, _ sdk.Request) (sdk.Result, error) {
		inner, cancel := context.WithTimeout(ctx, time.Millisecond)
		defer cancel()
		<-inner.Done()
		res, _, _ := failFrom(inner.Err(), "read the index's definitions: %v", inner.Err())
		return res, nil
	}
	bareError := func(ctx context.Context, _ string, _ sdk.Request) (sdk.Result, error) {
		<-ctx.Done()
		return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: ctx.Err().Error()}}}, nil
	}
	for name, h := range map[string]sdk.MethodHandler{"tool budget": ownBudget, "server limit, bare error": bareError} {
		res, err := srv.usageMiddleware(h)(context.Background(), methodCallTool, req)
		if err != nil {
			t.Fatal(err)
		}
		text := res.(*sdk.CallToolResult).Content[0].(*sdk.TextContent).Text
		if !strings.Contains(text, "error_code: timeout") || strings.Contains(text, "cancelled by the caller") ||
			!strings.Contains(text, "hint: ") || !strings.Contains(text, "narrower request") {
			t.Errorf("%s: a server-side deadline reported as:\n%s", name, text)
		}
	}

	// The caller's own cancellation stays a cancellation, whatever the
	// handler's own budget did.
	ctx, cancel := context.WithCancel(context.Background())
	cancelled := func(hctx context.Context, m string, r sdk.Request) (sdk.Result, error) {
		cancel()
		return ownBudget(hctx, m, r)
	}
	res, err := srv.usageMiddleware(cancelled)(ctx, methodCallTool, req)
	if err != nil {
		t.Fatal(err)
	}
	if text := res.(*sdk.CallToolResult).Content[0].(*sdk.TextContent).Text; !strings.Contains(text, "error_code: cancelled") {
		t.Fatalf("a caller's own cancellation must stay cancelled:\n%s", text)
	}
}
