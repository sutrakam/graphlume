package mcp

import (
	"context"

	"github.com/satyendrakumarsingh/graphlume/internal/declared"
)

// declaredNotes are the lines an answer carries about .graphlume/links.yml:
// the disputed pairs hidden from it, stale links and declared edges that
// disagree with an indexed one. A hidden edge is therefore never silently
// absent. Empty without a repository root or without the file.
func (s *Server) declaredNotes(ctx context.Context, runID int64) []string {
	root := s.deps.Config.RepoRoot
	if root == "" {
		return nil
	}
	f := declared.LoadForIndex(root)
	notes, err := s.deps.Registry.DeclaredNotes(ctx, runID, f)
	if err != nil {
		return nil
	}
	return notes
}
