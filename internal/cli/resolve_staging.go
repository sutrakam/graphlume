package cli

import (
	"context"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// stagedBinding is what binding the staging run did, for the index report.
type stagedBinding struct {
	Resolved   int64
	Tables     int64
	ConfigKeys int64
}

// bindStaging runs, on a run nobody can read yet, the passes `graphlume
// resolve` runs before its compiler passes, in the same order.
func bindStaging(ctx context.Context, reg *registry.Registry, runID int64, root string) (stagedBinding, error) {
	var out stagedBinding
	if err := reg.MarkFileRollupStale(ctx, runID); err != nil {
		return out, err
	}
	stats, err := pipeline.Resolve(ctx, reg, runID, pipeline.ResolveOptions{BatchSize: resolveBatchSize, RepoRoot: root})
	if err != nil {
		return out, fmt.Errorf("bind references: %w", err)
	}
	out.Resolved = stats.Resolved
	access, err := reg.BindTableAccesses(ctx, runID)
	if err != nil {
		return out, fmt.Errorf("link database queries: %w", err)
	}
	cfgUse, err := reg.BindConfigUsages(ctx, runID)
	if err != nil {
		return out, fmt.Errorf("link configuration keys: %w", err)
	}
	out.Tables, out.ConfigKeys = access.Bound, cfgUse.Bound
	if _, err := pipeline.BindDeclared(ctx, reg, runID, root); err != nil {
		return out, err
	}
	return out, nil
}
