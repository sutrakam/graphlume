package pipeline

import (
	"context"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/declared"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// BindDeclared applies the repository's .graphlume/links.yml to the run: its
// declared edges are written and its disputed pairs hidden. A repository
// without the file costs one failed open. It runs after every other binding
// pass so a dispute also hides an edge those passes wrote.
func BindDeclared(ctx context.Context, reg *registry.Registry, runID int64, root string) (registry.DeclaredStats, error) {
	if root == "" {
		return registry.DeclaredStats{}, nil
	}
	f, err := declared.Load(root)
	if err != nil {
		return registry.DeclaredStats{}, fmt.Errorf("declared edges: %w", err)
	}
	return reg.BindDeclaredEdges(ctx, runID, f)
}
