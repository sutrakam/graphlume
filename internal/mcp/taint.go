package mcp

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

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
	// One analysis at a time per server: each loads every file, symbol and
	// edge of the run, and four at once took a 17,700-file server from
	// 845 MB to 2.4 GB. A caller waits only as long as its own context.
	select {
	case s.taint.sem() <- struct{}{}:
	case <-ctx.Done():
		return failFrom(ctx.Err(), "taint: waiting for another analysis: %v", ctx.Err())
	}
	defer func() { <-s.taint.sem() }()
	stamp, _ := s.runStamp.Load().(string)
	key := fmt.Sprintf("%s|%d|%d", stamp, args.MaxCallDepth, args.MaxStatesPerSource)
	rep, ok := s.taint.get(key)
	if !ok {
		var fail *sdk.CallToolResult
		if rep, fail = s.analyzeTaint(ctx, runID, args); fail != nil {
			return fail, nil, nil
		}
		s.taint.put(key, rep)
	}
	return s.taintReply(ctx, call, runID, status, rep)
}

// taintCache holds the last whole-index analysis, keyed by the index state
// it read and its options: the analysis is a function of those alone, so a
// repeated call on an unchanged index is answered without walking it again.
type taintCache struct {
	once sync.Once
	ch   chan struct{}
	mu   sync.Mutex
	key  string
	rep  taint.Report
}

func (c *taintCache) sem() chan struct{} {
	c.once.Do(func() { c.ch = make(chan struct{}, 1) })
	return c.ch
}

func (c *taintCache) get(key string) (taint.Report, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if key == "" || c.key != key {
		return taint.Report{}, false
	}
	return c.rep, true
}

func (c *taintCache) put(key string, rep taint.Report) {
	if strings.HasPrefix(key, "|") {
		return // no stamp: the index state is unknown, so nothing is kept
	}
	c.mu.Lock()
	c.key, c.rep = key, rep
	c.mu.Unlock()
}

// analyzeTaint reads the run and walks it.
func (s *Server) analyzeTaint(ctx context.Context, runID int64, args taintArgs) (taint.Report, *sdk.CallToolResult) {
	fail := func(err error, format string) (taint.Report, *sdk.CallToolResult) {
		res, _, _ := failFrom(err, format, err)
		return taint.Report{}, res
	}
	files, err := s.deps.Registry.Files(ctx, runID)
	if err != nil {
		return fail(err, "read files: %v")
	}
	symbols, err := s.deps.Registry.Symbols(ctx, runID)
	if err != nil {
		return fail(err, "read symbols: %v")
	}
	edges, err := s.deps.Registry.Edges(ctx, runID)
	if err != nil {
		return fail(err, "read edges: %v")
	}
	rules := taint.DefaultRules()
	refs, err := s.deps.Registry.ReferencesNamed(ctx, runID, taint.SinkNames(rules))
	if err != nil {
		return fail(err, "read call sites: %v")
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
	if err := ctx.Err(); err != nil {
		// A walk cut short by the caller is partial: never kept.
		return fail(err, "taint: %v")
	}
	return rep, nil
}

func (s *Server) taintReply(ctx context.Context, call *sdk.CallToolRequest, runID int64, status string, rep taint.Report) (*sdk.CallToolResult, *Response, error) {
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
		Notes:         append([]string(nil), rep.Blindspots...), // the cached report is shared
	})
}
