package compat

import (
	"context"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Source is the part of the index this package reads, declared here at the
// consumer. *registry.Registry satisfies it.
type Source interface {
	Files(ctx context.Context, runID int64) ([]model.File, error)
	Symbols(ctx context.Context, runID int64) ([]model.Symbol, error)
	Edges(ctx context.Context, runID int64) ([]model.Edge, error)
	EndpointReport(ctx context.Context, runID int64) ([]registry.Endpoint, error)
}

var _ Source = (*registry.Registry)(nil)

// SideFromIndex builds the graph half of a Side from one indexed run. The
// caller adds Files (the .proto and .sql text), which an index does not keep.
func SideFromIndex(ctx context.Context, src Source, runID int64) (Side, error) {
	files, err := src.Files(ctx, runID)
	if err != nil {
		return Side{}, fmt.Errorf("compat: read files of run %d: %w", runID, err)
	}
	syms, err := src.Symbols(ctx, runID)
	if err != nil {
		return Side{}, fmt.Errorf("compat: read symbols of run %d: %w", runID, err)
	}
	edges, err := src.Edges(ctx, runID)
	if err != nil {
		return Side{}, fmt.Errorf("compat: read edges of run %d: %w", runID, err)
	}
	eps, err := src.EndpointReport(ctx, runID)
	if err != nil {
		return Side{}, fmt.Errorf("compat: read endpoints of run %d: %w", runID, err)
	}
	side := Side{Symbols: syms, Edges: edges, Paths: make(map[int64]string, len(files))}
	for _, f := range files {
		side.Paths[f.ID] = f.Path
	}
	for _, e := range eps {
		side.Routes = append(side.Routes, Route{Key: e.Signature, File: e.FilePath, Line: e.Line, Handler: e.HandlerOwner})
	}
	return side, nil
}
