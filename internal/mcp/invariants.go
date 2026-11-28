package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// InvariantBrief is a compact, human-approved architectural invariant attached
// just-in-time to MCP responses for matching targets.
type InvariantBrief struct {
	ID        string `json:"id"`
	Severity  string `json:"severity"`
	TargetKey string `json:"target_key,omitempty"`
	Title     string `json:"title"`
	Body      string `json:"body"`
}

func (s *Server) attachInvariants(ctx context.Context, r *Response) {
	if s.deps.Registry == nil || r == nil || len(r.Items) == 0 || len(r.Invariants) > 0 {
		return
	}
	var primaryFile, primarySymbol string
	for _, it := range r.Items {
		if it.Path == "" {
			continue
		}
		clean := filepath.ToSlash(it.Path)
		if primaryFile == "" {
			primaryFile = clean
		}
		if it.Name != "" && primarySymbol == "" {
			primarySymbol = clean + "::" + it.Name
			break
		}
	}
	if primaryFile == "" {
		return
	}
	invs, err := s.deps.Registry.ApprovedInvariantsForTargets(
		ctx,
		primaryFile,
		primarySymbol,
		registry.ModulePrefixesForFile(primaryFile),
		registry.DefaultMCPMaxItems,
		registry.DefaultMCPMaxBytes,
	)
	if err != nil || len(invs) == 0 {
		return
	}
	used := 0
	for _, inv := range invs {
		brief := InvariantBrief{
			ID:        inv.ID,
			Severity:  inv.Severity,
			TargetKey: inv.TargetKey,
			Title:     inv.Title,
			Body:      inv.Body,
		}
		b, _ := json.Marshal(brief)
		if len(r.Invariants) > 0 && used+len(b) > registry.DefaultMCPMaxBytes {
			break
		}
		used += len(b)
		r.Invariants = append(r.Invariants, brief)
		if len(r.Invariants) >= registry.DefaultMCPMaxItems || used >= registry.DefaultMCPMaxBytes {
			break
		}
	}
}
