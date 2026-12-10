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
//
// The file is committed with the repository, so its content never fails the
// run: an entry that cannot be applied is left out and reported in the
// stats' Invalid, as answers report it (registry.DeclaredNotes).
func BindDeclared(ctx context.Context, reg *registry.Registry, runID int64, root string) (registry.DeclaredStats, error) {
	if root == "" {
		return registry.DeclaredStats{}, nil
	}
	f := declared.LoadForIndex(root)
	st, err := reg.BindDeclaredEdges(ctx, runID, f)
	if err != nil {
		return st, fmt.Errorf("declared edges: %w", err)
	}
	return st, nil
}
