package cli

import (
	stdctx "context"
	"os"
	"path/filepath"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/sharedstore"
)

// registerThisProject adds the project to ~/.graphlume/registry.json so
// cross-project discovery and serve without --project find it. A failure is
// logged, not returned: the index works without it.
func registerThisProject(ctx stdctx.Context, g *Global, cfg config.Config, indexDir, primary string, version int) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	if err := multirepo.RegisterProject(ctx, home, multirepo.ProjectEntry{
		Name:          cfg.ProjectName,
		RootPath:      cfg.RepoRoot,
		DBPath:        primary,
		LockPath:      filepath.Join(indexDir, "reindex.lock"),
		Mode:          "single_repo",
		SchemaVersion: version,
		WatchPolicy:   "auto_lru",
	}); err != nil {
		g.Log().Warn("could not add the project to ~/.graphlume/registry.json", "error", err)
	}
}

// compilerCacheMaxAge is how long the compiler cache of a repository that is
// no longer registered is kept after its last change.
const compilerCacheMaxAge = 30 * 24 * time.Hour

// pruneCompilerCaches removes the compiler caches of repositories no longer
// registered and unused for compilerCacheMaxAge, at most once a day. It runs
// at the end of a background enrichment; a failure only leaves them for the
// next one.
func pruneCompilerCaches(g *Global) {
	pruneSharedStore(g)
	if os.Getenv(pipeline.SCIPCacheEnv) != "" {
		return // the caller's directory, not GraphLume's to tidy
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	reg, err := multirepo.LoadGlobalRegistry(home)
	if err != nil {
		return
	}
	keep := map[string]bool{pipeline.CompilerCacheKey(g.Config().RepoRoot): true}
	for _, p := range reg.Projects {
		keep[pipeline.CompilerCacheKey(p.RootPath)] = true
	}
	if n, freed, err := pipeline.PruneCompilerCache(keep, compilerCacheMaxAge, false); err == nil && n > 0 {
		g.Log().Info("removed the compiler caches of repositories no longer in use", "caches", n, "size", humanBytes(freed))
	}
}

// pruneSharedStore removes, at most once a day, the committed indexes of the
// project's shared store that no branch needs: it keeps the newest
// sharedstore.PruneKeepPerTip on each branch tip's history and every one
// committed in the last sharedstore.PruneMaxAge. The same pass keeps the
// store's parse cache in bounds (see Store.PruneIfDue). A checkout that uses
// neither the store's indexes (no .graphlume/store.json) nor its parse cache
// (the store is off, or it has none) leaves it alone.
func pruneSharedStore(g *Global) {
	root := g.Config().RepoRoot
	if _, ok := sharedstore.ReadPointer(root); !ok && parseCacheFor(g) == nil {
		return
	}
	s := sharedStoreFor(g)
	if s == nil {
		return
	}
	if n, err := s.PruneIfDue(root, time.Now()); err == nil && n > 0 {
		g.Log().Info("removed committed indexes no branch needs from the shared store", "indexes", n, "store", s.Dir)
	}
}
