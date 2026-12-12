package mcp

import (
	"context"

	"github.com/satyendrakumarsingh/graphlume/internal/declared"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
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
	notes, err := s.deps.Registry.DeclaredNotes(ctx, runID, declaredInput(declared.LoadForIndex(root)))
	if err != nil {
		return nil
	}
	return notes
}

// declaredInput is the parsed links.yml in the registry's terms. The pipeline
// has its own copy: the MCP server must not link the pipeline, which reaches
// the indexers and the download path.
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
