package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// rowWhy is what a definition's row in symbol and definition says about it
// beyond its declaration: the deploy chain of a deployment unit, the endpoint
// an RTK Query hook runs.
func (s *Server) rowWhy(ctx context.Context, runID int64, sym registry.SymbolHit) string {
	return joinWhy(s.deployWhy(ctx, runID, sym), s.hookWhy(ctx, runID, sym))
}

// rtkHookDetail prefixes pipeline.bindRTKHooks's edge detail.
const rtkHookDetail = "RTK Query hook of endpoint "

// hookWhy names the endpoint a generated RTK Query hook (useGetPostQuery)
// runs, with the line it is defined on. "" for anything else.
func (s *Server) hookWhy(ctx context.Context, runID int64, sym registry.SymbolHit) string {
	if !strings.HasPrefix(sym.Name, "use") || sym.Kind == string(model.KindFunction) || sym.Kind == string(model.KindMethod) {
		return ""
	}
	f := registry.EdgeFilter{MinConfidence: model.ConfidenceMedium, Kinds: []string{string(model.EdgeCalls)}}
	out, err := s.deps.Registry.OutgoingEdges(ctx, runID, sym.ID, 4, f)
	if err != nil {
		return ""
	}
	for _, e := range out {
		if strings.HasPrefix(e.Detail, rtkHookDetail) {
			return fmt.Sprintf("%s%s (%s:%d)", rtkHookDetail, e.DstName, e.EvidenceFile, e.EvidenceLine)
		}
	}
	return ""
}
