package cli

import (
	"context"
	"errors"
	"os"
	"sync"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

// indexReopener moves a running server's answers onto an index.db that was
// replaced under it.
//
// installIndex (index pull, snapshot pull) renames a new file over the path.
// SQLite keeps reading the inode it opened, so without this a server answers
// from the replaced index until it restarts. Before each tool call the path is
// stat'ed; when it names a different file, a fresh server is opened on it
// (with the same options) and the call is forwarded there, as pendingServer
// does once an index appears. The previous fresh server is closed once the
// calls it is serving have returned.
//
// Known limit: resources and prompts are still answered by the first server.
// They describe the project, not the index contents.
type indexReopener struct {
	ctx    context.Context
	g      *Global
	opts   agentServerOptions
	dbPath string

	mu     sync.Mutex
	opened os.FileInfo // the file current answers come from
	failed os.FileInfo // a replacement that would not open; not retried
	live   *reopenedServer
}

type reopenedServer struct {
	inv   *devmcp.Invoker
	stop  func()
	calls sync.WaitGroup
}

func (s *reopenedServer) retire() {
	s.calls.Wait()
	_ = s.inv.Close()
	s.stop()
}

// current returns the server to forward a call to, nil for "answer it
// yourself". A non-nil result has had calls.Add(1); the caller must Done it.
func (r *indexReopener) current() *reopenedServer {
	r.mu.Lock()
	defer r.mu.Unlock()
	keep := func() *reopenedServer {
		if r.live != nil {
			r.live.calls.Add(1)
		}
		return r.live
	}
	fi, err := os.Stat(r.dbPath)
	if err != nil {
		return keep() // mid-swap or removed: answer from what is open
	}
	if r.opened == nil {
		r.opened = fi
		return keep()
	}
	if os.SameFile(fi, r.opened) || (r.failed != nil && os.SameFile(fi, r.failed)) {
		return keep()
	}
	opts := r.opts
	opts.noReopen = true
	srv, stop, err := openAgentServer(r.ctx, r.g, opts)
	if err == nil {
		var inv *devmcp.Invoker
		if inv, err = srv.NewInvoker(r.ctx, "reopen"); err == nil {
			old := r.live
			r.live = &reopenedServer{inv: inv, stop: stop}
			r.opened, r.failed = fi, nil
			if old != nil {
				go old.retire()
			}
			return keep()
		}
		stop()
	}
	r.failed = fi
	r.g.Log().Warn("the index was replaced but the new file could not be opened; answering from the one already open",
		"path", r.dbPath, "error", err)
	return keep()
}

func (r *indexReopener) close() {
	r.mu.Lock()
	live := r.live
	r.live = nil
	r.mu.Unlock()
	if live != nil {
		live.retire()
	}
}

func (r *indexReopener) middleware(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		if method != "tools/call" {
			return next(ctx, method, req)
		}
		call, ok := req.(*sdk.CallToolRequest)
		if !ok || call.Params == nil {
			return next(ctx, method, req)
		}
		live := r.current()
		if live == nil {
			return next(ctx, method, req)
		}
		defer live.calls.Done()
		res, err := live.inv.Call(ctx, call.Params.Name, call.Params.Arguments)
		if err != nil {
			if errors.Is(err, devmcp.ErrUnknownTool) {
				return next(ctx, method, req)
			}
			return nil, err
		}
		out := &sdk.CallToolResult{
			Content: []sdk.Content{&sdk.TextContent{Text: res.Text}},
			IsError: res.IsError,
		}
		if len(res.Structured) > 0 {
			out.StructuredContent = res.Structured
		}
		return out, nil
	}
}
