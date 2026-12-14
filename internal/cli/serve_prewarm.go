package cli

import (
	"context"

	devmcp "github.com/sutrakam/graphlume/internal/mcp"
)

// servePrewarm is what serve runs beside the server once it is open: the
// warm-up studio and the UI hub already run (see internal/mcp/prewarm.go).
// A variable so a test can see that it is started and never waited for.
var servePrewarm = func(ctx context.Context, srv *devmcp.Server) { srv.PrewarmIndex(ctx) }

// startServePrewarm starts servePrewarm in the background, under a context
// derived from ctx, and returns the function that cancels it and waits for it
// to end. The caller defers that function after the deferred close of the
// server, so it runs first: the warm-up reads the index and must not outlive
// the handle it reads through.
func startServePrewarm(ctx context.Context, srv *devmcp.Server) (stop func()) {
	wctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		servePrewarm(wctx, srv)
	}()
	return func() {
		cancel()
		<-done
	}
}
