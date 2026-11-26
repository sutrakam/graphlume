package mcp

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/taint"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type taintCheckArgs struct {
	MaxCallDepth     int `json:"max_call_depth,omitempty" jsonschema:"Maximum call depth for inter-procedural taint propagation (default 8)."`
	MaxVisitedStates int `json:"max_visited_states,omitempty" jsonschema:"Maximum visited states per analysis (default 10000)."`
}

func (s *Server) registerTaintCheck(allowed map[string]bool) {
	if s.deps.Graph == nil {
		return
	}
	addTool(s, allowed, &sdk.Tool{
		Name:        "taint_check",
		Description: toolDescriptions()["taint_check"],
	}, s.runTaintCheck)
}

func (s *Server) runTaintCheck(ctx context.Context, call *sdk.CallToolRequest, args taintCheckArgs) (*sdk.CallToolResult, *Response, error) {
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, call, err)
	}
	files, err := s.deps.Registry.Files(ctx, runID)
	if err != nil {
		return failFrom(err, "read files: %v", err)
	}
	symbols, err := s.deps.Registry.Symbols(ctx, runID)
	if err != nil {
		return failFrom(err, "read symbols: %v", err)
	}
	edges, err := s.deps.Registry.Edges(ctx, runID)
	if err != nil {
		return failFrom(err, "read edges: %v", err)
	}
	filePath := make(map[int64]string, len(files))
	for _, f := range files {
		filePath[f.ID] = filepath.ToSlash(f.Path)
	}

	rep := taint.Analyze(ctx, symbols, edges, filePath, taint.DefaultRules(), taint.Options{
		MaxCallDepth:     args.MaxCallDepth,
		MaxVisitedStates: args.MaxVisitedStates,
	})
	items := make([]Item, 0, len(rep.Findings))
	for _, f := range rep.Findings {
		var p string
		var ln int
		if len(f.Path) > 0 {
			p = f.Path[0].File
			ln = f.Path[0].Line
		}
		items = append(items, Item{
			Name:       f.RuleID,
			Kind:       f.Severity,
			Path:       p,
			Line:       ln,
			Confidence: f.Confidence,
			Why:        f.Summary,
		})
	}
	summary := fmt.Sprintf("%d taint finding(s) across %d visited state(s).", len(rep.Findings), rep.VisitedStates)
	return s.reply(ctx, call, &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       summary,
		Items:         items,
		Notes:         rep.Blindspots,
	})
}
