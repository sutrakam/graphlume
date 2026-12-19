package pipeline

import (
	"context"
	"fmt"

	"github.com/sutrakam/graphlume/internal/declared"
	"github.com/sutrakam/graphlume/internal/registry"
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
	// Framework dispatch edges first: a dispute in links.yml hides one of
	// those as it hides any other inferred edge.
	if _, err := BindDispatch(ctx, reg, runID); err != nil {
		return registry.DeclaredStats{}, err
	}
	if _, err := BindConstantTopics(ctx, reg, runID); err != nil {
		return registry.DeclaredStats{}, err
	}
	if root == "" {
		return registry.DeclaredStats{}, nil
	}
	st, err := reg.BindDeclaredEdges(ctx, runID, declaredInput(declared.LoadForIndex(root)))
	if err != nil {
		return st, fmt.Errorf("declared edges: %w", err)
	}
	return st, nil
}

// declaredInput hands the parsed links.yml to the registry in the registry's
// own terms: the storage layer takes the entries, never the file's reader.
func declaredInput(f declared.File) registry.Declared {
	in := registry.Declared{Path: declared.Path, Invalid: f.Invalid}
	for _, l := range f.Links {
		in.Links = append(in.Links, registry.DeclaredLink(l))
	}
	for _, d := range f.Disputed {
		in.Disputed = append(in.Disputed, registry.DeclaredPair(d))
	}
	return in
}
