package mcp

import (
	"context"
	"fmt"

	"github.com/sutrakam/graphlume/internal/registry"
)

// proofPendingNotes says, for each definition in syms, how many of its
// compiler-proven relationships were lowered to high because code they join
// changed after the compiler ran, and why (registry.LowerEdited): the symbol
// answer lists no relationships, so without this a lowering would be silent
// there. callers and callees carry the reason on each row already.
func (s *Server) proofPendingNotes(ctx context.Context, runID int64, syms []registry.SymbolHit) []string {
	var out []string
	for _, sym := range syms {
		n, reason, err := s.deps.Registry.ProofPendingOf(ctx, runID, sym.ID)
		if err != nil || n == 0 {
			continue
		}
		out = append(out, fmt.Sprintf(
			"%d compiler-proven relationship(s) of %s (%s:%d) are high, not exact, until re-proved: %s.",
			n, sym.Name, sym.FilePath, sym.StartLine, reason))
	}
	return out
}
