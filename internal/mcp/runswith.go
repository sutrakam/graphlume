package mcp

import (
	"context"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// maxRunsWith bounds the relationship rows one definition adds.
const maxRunsWith = 6

// runsWithItems lists what runs for a definition without the definition
// calling it, which its source excerpt cannot show: the framework
// dependencies its parameters ask for (FastAPI's Depends), those declared on
// the routes it handles or on their routers, and, for a module-level name
// bound to an instance, the class it is an instance of and the __call__ a
// call through the name reaches. They are the definition tool's "immediate
// relationships" for code a framework wires together. seen keeps one row per
// target across the definitions of one answer.
func (s *Server) runsWithItems(ctx context.Context, runID int64, sym registry.SymbolHit, floor model.Confidence, seen map[string]bool) []Item {
	if sym.ID == 0 {
		return nil
	}
	links, err := s.deps.Registry.RunsWith(ctx, runID, sym.ID, floor, maxRunsWith)
	if err != nil || len(links) == 0 {
		return nil
	}
	var items []Item
	for _, l := range links {
		var why string
		switch {
		case l.Call:
			why = "what calling " + sym.Name + " runs: it is an instance of " + l.Route + ", which defines __call__"
		case l.Instance:
			why = sym.Name + " is an instance of this class"
		case l.Route != "":
			why = "runs before " + l.Route + ", which " + sym.Name + " handles (" + l.Detail + ")"
		default:
			why = "runs for " + sym.Name + " (" + l.Detail + ")"
		}
		key := l.FilePath + "\x00" + l.Name + "\x00" + why
		if seen[key] {
			continue
		}
		seen[key] = true
		items = append(items, Item{
			Kind: l.Kind, Name: l.Name, Path: l.FilePath, Line: l.StartLine,
			Confidence: l.Confidence, Source: l.Source, Why: why,
		})
	}
	return items
}
