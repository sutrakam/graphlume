package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"

	"github.com/sutrakam/graphlume/internal/registry"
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

// answerTarget is what an answer is about: a definition, or a file when name
// is empty.
type answerTarget struct {
	path, name string
	id         int64 // the definition's symbol id, 0 when it is not known
}

// takeTarget is what r is about: the definition the call selected, else the
// first item that has a path. The first row of callers or impact is a caller,
// not the definition asked about, so the rows are only the fallback.
func takeTarget(ctx context.Context, r *Response, scope []string) answerTarget {
	if sc := scratchFrom(ctx); sc != nil && sc.target != nil {
		t := *sc.target
		sc.target = nil // the next answer of a batch is about something else
		if inPathScope(scope, t.path) {
			return t
		}
	}
	var t answerTarget
	for _, it := range r.Items {
		if it.Path == "" {
			continue
		}
		if t.path == "" {
			t.path = filepath.ToSlash(it.Path)
		}
		if it.Name != "" {
			return answerTarget{path: filepath.ToSlash(it.Path), name: it.Name}
		}
	}
	return t
}

func (s *Server) attachInvariants(ctx context.Context, r *Response, t answerTarget) {
	if s.deps.Registry == nil || r == nil || len(r.Invariants) > 0 || t.path == "" {
		return
	}
	primaryFile, primarySymbol := t.path, ""
	if t.name != "" {
		primarySymbol = t.path + "::" + t.name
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
