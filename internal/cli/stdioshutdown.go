package cli

import (
	"context"
	"errors"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// A signal must stop the work in flight, not wait for it (E2E D9).
//
// The SDK hides the cancellation of its root context from handlers: a call
// in flight when SIGTERM arrived ran to the end, and its graceful close then
// waited for a read of stdin that only the client can end. A client that
// follows the MCP stdio shutdown (close stdin, wait, SIGTERM, SIGKILL) had to
// kill the server. End of input on its own is different: the filter holds it
// back until the requests already sent are answered (see stdioSession),
// because a client that writes its requests and closes the pipe is waiting
// for those answers.

// errServerShutdown is why a call in flight was cancelled when serve stopped.
var errServerShutdown = errors.New("the server is shutting down")

// shutdownGrace bounds how long a stopping server waits for the calls it
// cancelled to write their answers.
const shutdownGrace = 3 * time.Second

// cancelOnShutdown cancels the context of every call in flight once shutdown
// is done.
func cancelOnShutdown(shutdown context.Context) sdk.Middleware {
	return func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			ctx, cancel := context.WithCancelCause(ctx)
			defer cancel(nil)
			stop := context.AfterFunc(shutdown, func() { cancel(errServerShutdown) })
			defer stop()
			return next(ctx, method, req)
		}
	}
}

// runStdioSession runs one stdio session until it ends or ctx is cancelled.
//
// On cancellation the calls in flight are cancelled (cancelOnShutdown, bound
// to ctx) while the SDK's own context is still live, because once the SDK
// starts closing it refuses every write and their answers would be lost.
// After the answers, or grace, the SDK is stopped, and given grace to close.
func runStdioSession(ctx context.Context, run func(context.Context) error, sess *stdioSession, grace time.Duration) error {
	sdkCtx, stopSDK := context.WithCancel(context.WithoutCancel(ctx))
	defer stopSDK()
	done := make(chan error, 1)
	go func() { done <- run(sdkCtx) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	answered := make(chan struct{})
	go func() {
		sess.waitIdle(grace)
		close(answered)
	}()
	select {
	case err := <-done:
		return err
	case <-answered:
	}
	stopSDK()
	select {
	case <-done: //nolint:errcheck // the caller asked to stop: ctx.Err() is the answer
	case <-time.After(grace):
	}
	return ctx.Err()
}
