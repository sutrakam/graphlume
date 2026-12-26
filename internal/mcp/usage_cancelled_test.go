package mcp

import (
	"context"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// A call whose caller went away before the answer (a person left the page) is
// not a failure of the tool: it is counted, and counted apart.
func TestACallTheCallerLeftIsCancelledNotFailed(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	req := &sdk.CallToolRequest{Session: new(sdk.ServerSession), Params: &sdk.CallToolParamsRaw{Name: "callers"}}

	left, leave := context.WithCancel(context.Background())
	waits := srv.usageMiddleware(func(ctx context.Context, _ string, _ sdk.Request) (sdk.Result, error) {
		leave()
		<-ctx.Done()
		res, _, _ := failFrom(ctx.Err(), "read the committed index: %v", ctx.Err())
		return res, nil
	})
	if _, err := waits(left, methodCallTool, req); err != nil {
		t.Fatal(err)
	}
	fails := srv.usageMiddleware(func(context.Context, string, sdk.Request) (sdk.Result, error) {
		res, _, _ := failWith("not_found", "", "no such definition")
		return res, nil
	})
	if _, err := fails(context.Background(), methodCallTool, req); err != nil {
		t.Fatal(err)
	}

	key, _ := srv.usageKeyOf(req)
	got := srv.usage.forKey(key).snapshot()
	if got.Calls != 2 || got.Cancelled != 1 || got.Failures != 1 {
		t.Errorf("calls %d, cancelled %d, failures %d; want 2, 1 and 1", got.Calls, got.Cancelled, got.Failures)
	}
	if len(got.Tools) != 1 || got.Tools[0].Cancelled != 1 || got.Tools[0].ToolErrors != 1 {
		t.Errorf("tools = %+v; want one row with one cancelled call and one error", got.Tools)
	}
}
