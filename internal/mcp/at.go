package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/revision"
	"github.com/satyendrakumarsingh/graphlume/internal/sharedstore"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// atActions are the front-door actions a call may ask at another revision:
// they answer from the index alone, never from source read off the working
// tree, which is not that revision.
var atActions = map[string]bool{
	"symbol": true, "definition": true, "search": true, "callers": true, "callees": true,
	"references": true, "refs": true, "implementations": true,
	"paths": true, "find_paths": true, "trace": true, "find_paths_matching": true,
}

// answerAt answers a front-door call at the revision args.At names: it opens
// that revision's index (kept by the shared store, or built into a temporary
// one when the server can build), answers the same action on a read-only
// server over it, and labels the answer with the commit. A temporary index
// is removed before the answer is returned.
func (s *Server) answerAt(ctx context.Context, req *sdk.CallToolRequest, action string, args frontdoorArgs) (*sdk.CallToolResult, *Response, error) {
	rev := strings.TrimSpace(args.At)
	if !atActions[action] {
		return failWith("invalid_argument",
			"Pass at only with symbol, search, callers, callees, references, implementations or paths; ask other actions without it.",
			"action %q does not answer at another revision", action)
	}
	ix, err := s.openRevision(ctx, rev)
	if errors.Is(err, revision.ErrNotKept) || errors.Is(err, sharedstore.ErrNoStore) {
		return failWith("not_found",
			"Index that commit first ('graphlume index' there keeps its index in the shared store), or ask with --at from the CLI, which builds one.",
			"no index of %s is kept, and this server builds none", rev)
	}
	if err != nil {
		return failFrom(err, "cannot answer at %s: %v", rev, err)
	}
	defer func() { _ = ix.Close() }()

	db, err := store.Open(ctx, store.Options{Path: ix.Path, ReadOnly: true})
	if err != nil {
		return failFrom(err, "open the index of %s: %v", ix.Short(), err)
	}
	defer func() { _ = db.Close() }()
	cfg := s.deps.Config
	cfg.ReadOnly, cfg.AllowEdits = true, false
	sub, err := New(Deps{
		Registry:  registry.New(db),
		Graph:     graph.New(db),
		Config:    cfg,
		Limits:    s.deps.Limits,
		PathScope: s.deps.PathScope,
	})
	if err != nil {
		return failFrom(err, "answer at %s: %v", ix.Short(), err)
	}
	sub.at = ix
	args.At = ""
	return sub.frontdoorDispatch(ctx, req, args)
}

// openRevision opens rev's index through Deps.OpenRevision, or from the
// shared store alone when the server was given no way to build one.
func (s *Server) openRevision(ctx context.Context, rev string) (*revision.Index, error) {
	if s.deps.OpenRevision != nil {
		return s.deps.OpenRevision(ctx, rev)
	}
	root := s.deps.Config.RepoRoot
	if root == "" {
		return nil, fmt.Errorf("no repository root is configured, so %s cannot be named", rev)
	}
	return revision.Open(ctx, root, rev, revision.Options{})
}
