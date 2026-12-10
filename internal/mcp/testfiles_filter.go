package mcp

import (
	"context"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
)

// testFiles lists the run's files that capability.IsTestPath reads as test
// code, for registry.EdgeFilter.ExcludeFiles.
func (s *Server) testFiles(ctx context.Context, runID int64) ([]string, error) {
	files, err := s.deps.Registry.Files(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}
	var out []string
	for _, f := range files {
		if capability.IsTestPath(f.Path) {
			out = append(out, f.Path)
		}
	}
	return out, nil
}
