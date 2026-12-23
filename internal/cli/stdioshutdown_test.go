package cli

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Cancelling serve (SIGTERM, SIGINT, the parent gone) mid-call cancels the
// call and ends the session although the client keeps stdin open (E2E D9).
func TestStdioSessionStopsTheCallInFlightOnShutdown(t *testing.T) {
	parallelTest(t)
	started := make(chan struct{})
	cause := make(chan error, 1)
	srv := sdk.NewServer(&sdk.Implementation{Name: "t", Version: "1"}, nil)
	sdk.AddTool(srv, &sdk.Tool{Name: "block"}, func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, any, error) {
		close(started)
		<-ctx.Done()
		cause <- context.Cause(ctx)
		return nil, nil, ctx.Err()
	})

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	srv.AddReceivingMiddleware(cancelOnShutdown(ctx))

	stdin, client := io.Pipe() // never closed: the client keeps stdin open
	defer client.Close()
	var out lockedBuf
	sess := newStdioSession(&out)
	transport := &sdk.IOTransport{
		Reader: io.NopCloser(newSessionFilter(stdin, sess, nil)),
		Writer: nopWriteCloser{sess.Writer()},
	}
	ended := make(chan error, 1)
	go func() {
		ended <- runStdioSession(ctx, func(c context.Context) error { return srv.Run(c, transport) }, sess, 5*time.Second)
	}()

	go func() {
		for _, line := range []string{
			`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}`,
			`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"block","arguments":{}}}`,
		} {
			_, _ = io.WriteString(client, line+"\n")
		}
	}()
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("the tool call never started")
	}

	stop()
	select {
	case got := <-cause:
		if !errors.Is(got, errServerShutdown) {
			t.Errorf("the call was cancelled by %v, want the shutdown", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not cancel the call in flight")
	}
	select {
	case err := <-ended:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("session ended with %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the session did not end while stdin stayed open")
	}
	if !strings.Contains(out.String(), `"id":2`) {
		t.Errorf("the cancelled call was not answered: %q", out.String())
	}
}
