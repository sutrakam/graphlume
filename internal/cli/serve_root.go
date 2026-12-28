package cli

import (
	"context"
	"errors"
	"os"

	"github.com/sutrakam/graphlume/internal/config"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/store"
)

// The `root` argument of a one-project server (mcp root.go): a call naming
// a registered repository, or a linked worktree of one, is answered from
// that checkout's own index by a tool server this process opens for it and
// keeps in a multirepo.Pool under its byte budget.

// rootRouterFor is the `root` routing of a server answering for g's project,
// and the function that closes the checkouts it opened. ctx bounds every
// tool server it opens. It answers only for the project's own worktrees and
// the checkouts inside it unless allowAny (serve --allow-any-root) or
// serve.allow_any_root in user config opts in to every registered
// repository.
func rootRouterFor(ctx context.Context, g *Global, opts agentServerOptions, allowAny bool) (*devmcp.RootRouter, func()) {
	pool := multirepo.NewPool(multirepo.RuntimePoolConfig{}, checkoutRuntime(ctx, g, opts))
	return &devmcp.RootRouter{
		Self:       multirepo.CanonicalPath(g.Config().RepoRoot),
		Registered: registeredRoots,
		Pool:       pool,
		AllowAny:   allowAny || g.Config().ServeAllowAnyRoot,
	}, pool.Close
}

// registeredRoots are the roots of the repositories in
// ~/.graphlume/registry.json; none when it cannot be read.
func registeredRoots() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	reg, err := multirepo.LoadGlobalRegistry(home)
	if err != nil || reg == nil {
		return nil
	}
	out := make([]string, 0, len(reg.Projects))
	for _, p := range reg.Projects {
		out = append(out, p.RootPath)
	}
	return out
}

// checkoutRuntime opens the tool server of one checkout for the pool. A
// checkout with no index yet starts from the shared store or another
// worktree's live index (seedFromSharedStore), as a new worktree's auto-index
// pass does; with none to seed from, the answer says to build one there.
//
// The server records no audit lines and takes no `root` of its own: the
// server the call came in on records it as routed, and routes it.
func checkoutRuntime(ctx context.Context, g *Global, opts agentServerOptions) multirepo.RuntimeBuilder {
	opts.RootRouter, opts.RootsView, opts.AuditGate = nil, nil, nil
	opts.NoAudit, opts.Audit, opts.AuditPath = true, nil, ""
	opts.Estate, opts.EstateOptional = "", true
	return func(_ context.Context, root string) (*multirepo.Runtime, error) {
		cfg, err := config.Load(root)
		if err != nil {
			return nil, err
		}
		sub := g.cloneForBackground(0, false)
		sub.background = false
		sub.Project, sub.cfg, sub.dbOverride = root, cfg, ""
		dbPath := sub.DBPath()
		if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
			seedFromSharedStore(ctx, sub)
		}
		// Taken before the open, so a swap during it is noticed at the next
		// call.
		gen := store.CurrentGeneration(dbPath)
		// The server's own context, not the call's: the runtime outlives it.
		srv, stop, err := openAgentServer(ctx, sub, opts)
		if errors.Is(err, errNotIndexed) {
			return nil, classed(devmcp.ErrRootNotIndexed, err)
		}
		if err != nil {
			return nil, err
		}
		inv, err := srv.NewInvoker(ctx, "root")
		if err != nil {
			stop()
			return nil, err
		}
		return &multirepo.Runtime{
			Value: inv,
			Bytes: multirepo.EstimateIndexBytes(dbPath),
			Stale: gen.Replaced,
			Close: func() {
				_ = inv.Close()
				stop()
			},
		}, nil
	}
}
