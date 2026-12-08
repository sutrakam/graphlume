package cli

import (
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
	"github.com/satyendrakumarsingh/graphlume/internal/uihub"
)

// hubEnricher is what the portal's Raise accuracy button starts: the detached
// `graphlume enrich` that resolve starts at a terminal, in the project the hub
// names. It never lets the repository's own build run (no --allow-repo-build).
type hubEnricher struct{}

var _ uihub.Enricher = hubEnricher{}

func (hubEnricher) Start(root, indexPath string) (bool, error) {
	indexDir := filepath.Dir(indexPath)
	if s, ok := enrich.Load(indexDir); ok && s.Running() {
		// One enricher at a time; asked again, it re-plans before it finishes.
		return true, safefile.WriteNoFollow(filepath.Join(enrich.Dir(indexDir), enrichRerun), nil, 0o600)
	}
	return false, spawnEnricherAt(root, indexDir, false)
}
