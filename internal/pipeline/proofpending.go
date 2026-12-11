package pipeline

import (
	"context"

	"github.com/satyendrakumarsingh/graphlume/internal/proofcache"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// ProofPending returns, sorted, the files among paths whose compiler proof is
// outdated. It is proofcache.Pending, which reads the sidecars this package
// writes; see there.
func ProofPending(ctx context.Context, reg *registry.Registry, runID int64, root string, paths []string) ([]string, error) {
	return proofcache.Pending(ctx, reg, runID, root, paths)
}
