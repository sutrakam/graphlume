package cli

import (
	stdctx "context"
	"os"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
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
