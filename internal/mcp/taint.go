package mcp

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/taint"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type taintArgs struct {
	MaxCallDepth       int `json:"max_call_depth,omitempty" jsonschema:"Most CALLS hops from an entry point. Default 8."`
	MaxStatesPerSource int `json:"max_states_per_source,omitempty" jsonschema:"Each entry point's own budget of definitions visited, so one large handler cannot starve the others. Default 2000."`
}

func (s *Server) registerTaint(allowed map[string]bool) {
	if s.deps.Graph == nil {
		return
	}
	addTool(s, allowed, &sdk.Tool{
		Name:        "taint",
		Description: toolDescriptions()["taint"],
	}, s.runTaint)
}

func (s *Server) runTaint(ctx context.Context, call *sdk.CallToolRequest, args taintArgs) (*sdk.CallToolResult, *Response, error) {
	if args.MaxCallDepth < 0 || args.MaxCallDepth > 32 {
		return failWith("invalid_argument", "Pass max_call_depth from 1 to 32.", "max_call_depth %d is out of range", args.MaxCallDepth)
	}
	if args.MaxStatesPerSource < 0 || args.MaxStatesPerSource > 100000 {
		return failWith("invalid_argument", "Pass max_states_per_source from 1 to 100000.", "max_states_per_source %d is out of range", args.MaxStatesPerSource)
	}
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
	rules := taint.DefaultRules()
	refs, err := s.deps.Registry.ReferencesNamed(ctx, runID, taint.SinkNames(rules))
	if err != nil {
		return failFrom(err, "read call sites: %v", err)
	}
	filePath := make(map[int64]string, len(files))
	for _, f := range files {
		filePath[f.ID] = filepath.ToSlash(f.Path)
	}
	sites := make([]taint.CallSite, 0, len(refs))
	for _, r := range refs {
		if strings.Contains(r.Kind, "call") {
			sites = append(sites, taint.CallSite{File: filepath.ToSlash(r.File), Line: r.Line, Name: r.Name, Receiver: r.Receiver})
		}
	}

	rep := taint.Analyze(ctx, taint.Input{Symbols: symbols, Edges: edges, FilePath: filePath, Sites: sites}, rules, taint.Options{
		MaxCallDepth:       args.MaxCallDepth,
		MaxStatesPerSource: args.MaxStatesPerSource,
	})
	items := make([]Item, 0, len(rep.Findings))
	for _, f := range rep.Findings {
		hops := make([]string, 0, len(f.Path))
		for _, st := range f.Path {
			hops = append(hops, fmt.Sprintf("%s (%s:%d)", st.Symbol, st.File, st.Line))
		}
		items = append(items, Item{
			Name:       f.RuleID,
			Kind:       f.Severity,
			Path:       f.Path[0].File,
			Line:       f.Path[0].Line,
			Confidence: f.Confidence,
			Why:        f.Summary + ": " + strings.Join(hops, " -> "),
		})
	}
	summary := fmt.Sprintf("%d call path(s) from %d entry point(s) to a sink, %d definition(s) visited. "+
		"Leads to inspect, not proven data flows; none is exact.", len(rep.Findings), rep.Sources, rep.VisitedStates)
	if len(rep.Findings) == 0 {
		summary = fmt.Sprintf("No call path to a sink was found from %d entry point(s). That is unresolved, "+
			"not clean: see the notes for what was not followed.", rep.Sources)
	}
	return s.reply(ctx, call, &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       summary,
		Items:         items,
		Notes:         rep.Blindspots,
	})
}
