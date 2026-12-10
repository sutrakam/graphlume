package mcp

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/pdg"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/taint"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type taintArgs struct {
	MaxCallDepth       int      `json:"max_call_depth,omitempty" jsonschema:"Most CALLS hops from an entry point. Default 8."`
	MaxStatesPerSource int      `json:"max_states_per_source,omitempty" jsonschema:"Each entry point's own budget of definitions visited, so one large handler cannot starve the others. Default 2000."`
	Files              []string `json:"files,omitempty" jsonschema:"Changed files, relative to the repository root: walk only the entry points that reach a definition in one. Default: the working tree's changed files (git status)."`
	Scope              string   `json:"scope,omitempty" jsonschema:"'auto' (the default) is diff-scoped when files are named or the working tree has changes, and walks every entry point otherwise; 'full' always walks every entry point."`
}

// taintMaxFiles caps the files one call may name.
const taintMaxFiles = 10_000

// taintTreeReadLimit bounds the git status that finds the working tree's
// changes; on a 17,700-file checkout it takes 100-200 ms.
const taintTreeReadLimit = 5 * time.Second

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
	switch args.Scope {
	case "", "auto":
	case "full":
		if len(args.Files) > 0 {
			return failWith("invalid_argument", "Pass files, or scope 'full', not both.", "scope 'full' walks every entry point, so files cannot narrow it")
		}
	default:
		return failWith("invalid_argument", "Pass scope 'auto' or 'full'.", "scope %q is not one of auto, full", args.Scope)
	}
	if len(args.Files) > taintMaxFiles {
		return failWith("invalid_argument", fmt.Sprintf("Pass at most %d files.", taintMaxFiles), "%d files named", len(args.Files))
	}
	changed, err := taintFiles(s.deps.Config.RepoRoot, args.Files)
	if err != nil {
		return failEcho("invalid_argument", "Pass paths relative to the repository root, inside it.", "a named file is not a path inside the repository"+errEvidenceTail, err.Error())
	}
	var notes []string
	if args.Scope != "full" && len(changed) == 0 {
		changed, notes = s.taintWorkingChanges(ctx)
	}

	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, call, err)
	}
	// One analysis at a time per server: a whole-index walk reads much of
	// the index, and four at once took a 17,700-file server from 845 MB to
	// 2.4 GB. A caller waits only as long as its own context.
	select {
	case s.taint.sem() <- struct{}{}:
	case <-ctx.Done():
		return failFrom(ctx.Err(), "taint: waiting for another analysis: %v", ctx.Err())
	}
	defer func() { <-s.taint.sem() }()
	stamp, _ := s.runStamp.Load().(string)
	key := fmt.Sprintf("%s|%d|%d|%s", stamp, args.MaxCallDepth, args.MaxStatesPerSource, strings.Join(changed, "\x00"))
	rep, ok := s.taint.get(key)
	if !ok {
		var fail *sdk.CallToolResult
		if rep, fail = s.analyzeTaint(ctx, call, runID, args, taint.Scope{Changed: changed}); fail != nil {
			return fail, nil, nil
		}
		s.taint.put(key, rep)
	}
	return s.taintReply(ctx, call, runID, status, rep, notes)
}

// taintFiles turns the files a caller named into the index's paths, sorted
// and without repeats. They are only looked up in the index, never read, but
// a path outside the repository can name nothing in it and is refused.
func taintFiles(root string, files []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		p := repoRelative(root, f)
		if p == "" || strings.ContainsRune(p, 0) {
			return nil, fmt.Errorf("files: an empty path")
		}
		p = path.Clean(filepath.ToSlash(p))
		if path.IsAbs(p) || filepath.IsAbs(p) || filepath.VolumeName(p) != "" || p == ".." || strings.HasPrefix(p, "../") {
			return nil, fmt.Errorf("files: %q is not inside the repository", clipEchoed(f))
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out, nil
}

// taintWorkingChanges returns the working tree's changed files, untracked
// ones included (a new handler is a new file), or none with a note saying
// why the walk is not scoped to them.
func (s *Server) taintWorkingChanges(ctx context.Context) ([]string, []string) {
	root := s.deps.Config.RepoRoot
	if root == "" {
		return nil, []string{"No repository root is configured, so the working tree's changes are unknown: every entry point was walked."}
	}
	readCtx, cancel := context.WithTimeout(ctx, taintTreeReadLimit)
	defer cancel()
	files, err := s.workingChanges(readCtx, root)
	if err != nil {
		return nil, []string{fmt.Sprintf("The working tree's changes could not be read (%s), so every entry point was walked.", clipEchoed(err.Error()))}
	}
	out, _ := taintFiles(root, files)
	return out, nil
}

// taintCache holds the last analysis, keyed by the index state it read, its
// options and the changed files it was scoped to: the analysis is a function
// of those alone, so a repeated call on an unchanged index is answered
// without walking it again.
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

// analyzeTaint walks the run, reading only what the walk reaches.
func (s *Server) analyzeTaint(ctx context.Context, call *sdk.CallToolRequest, runID int64, args taintArgs, scope taint.Scope) (taint.Report, *sdk.CallToolResult) {
	rep, err := taint.Walk(ctx, taintGraph{reg: s.deps.Registry, runID: runID}, taint.DefaultRules(), taint.Options{
		MaxCallDepth:       args.MaxCallDepth,
		MaxStatesPerSource: args.MaxStatesPerSource,
		OnLevel:            levelProgress(ctx, call, "taint"),
	}, scope)
	if err == nil {
		err = ctx.Err() // a walk cut short by the caller is partial: never kept
	}
	if err != nil {
		res, _, _ := failFrom(err, "taint: %v", err)
		return taint.Report{}, res
	}
	return rep, nil
}

// taintGraph is one run of the registry as taint.Walk reads it.
type taintGraph struct {
	reg   *registry.Registry
	runID int64
}

func (g taintGraph) ExposedDefinitions(ctx context.Context) ([]int64, error) {
	return g.reg.EdgeTargets(ctx, g.runID, model.EdgeExposes)
}

func (g taintGraph) DefinitionsNamed(ctx context.Context, name string) ([]taint.Definition, error) {
	ps, err := g.reg.PlacedSymbolsNamed(ctx, g.runID, name)
	return placedDefinitions(ps), err
}

func (g taintGraph) Definitions(ctx context.Context, ids []int64) ([]taint.Definition, error) {
	ps, err := g.reg.PlacedSymbols(ctx, g.runID, ids)
	return placedDefinitions(ps), err
}

func (g taintGraph) DefinitionsIn(ctx context.Context, files []string) ([]taint.Definition, error) {
	byFile, err := g.reg.DefinitionsInFiles(ctx, g.runID, files)
	if err != nil {
		return nil, err
	}
	var out []taint.Definition
	for _, f := range files {
		if fd := byFile[f]; fd != nil {
			for _, s := range fd.Symbols {
				out = append(out, taint.Definition{Symbol: s, File: filepath.ToSlash(f)})
			}
		}
	}
	return out, nil
}

func (g taintGraph) EdgesFrom(ctx context.Context, ids []int64, kinds ...model.EdgeKind) ([]model.Edge, error) {
	return g.reg.EdgesFrom(ctx, g.runID, ids, kinds...)
}

func (g taintGraph) EdgesInto(ctx context.Context, ids []int64, kinds ...model.EdgeKind) ([]model.Edge, error) {
	return g.reg.EdgesInto(ctx, g.runID, ids, kinds...)
}

func (g taintGraph) CallSitesIn(ctx context.Context, files, names []string) ([]taint.CallSite, error) {
	refs, err := g.reg.ReferencesNamedIn(ctx, g.runID, names, files)
	if err != nil {
		return nil, err
	}
	sites := make([]taint.CallSite, 0, len(refs))
	for _, r := range refs {
		if strings.Contains(r.Kind, "call") {
			sites = append(sites, taint.CallSite{File: filepath.ToSlash(r.File), Line: r.Line, Name: r.Name, Receiver: r.Receiver})
		}
	}
	return sites, nil
}

func placedDefinitions(ps []registry.PlacedSymbol) []taint.Definition {
	out := make([]taint.Definition, len(ps))
	for i, p := range ps {
		out[i] = taint.Definition{Symbol: p.Symbol, File: filepath.ToSlash(p.Path)}
	}
	return out
}

func (s *Server) taintReply(ctx context.Context, call *sdk.CallToolRequest, runID int64, status string, rep taint.Report, notes []string) (*sdk.CallToolResult, *Response, error) {
	items := make([]Item, 0, len(rep.Findings))
	// With the program dependence graph on (index --pdg), each path's sink
	// says which conditions guard it.
	_, pdgOn := pdg.Load(s.deps.MetaDir)
	pdgFiles := map[string]*pdg.File{}
	for _, f := range rep.Findings {
		hops := make([]string, 0, len(f.Path))
		for _, st := range f.Path {
			hops = append(hops, fmt.Sprintf("%s (%s:%d)", st.Symbol, st.File, st.Line))
		}
		why := f.Summary + ": " + strings.Join(hops, " -> ")
		if pdgOn {
			last := f.Path[len(f.Path)-1]
			if note := s.pdgGatesNote(ctx, runID, last.File, last.Line, pdgFiles); note != "" {
				why += "; " + note
			}
		}
		items = append(items, Item{
			Name:       f.RuleID,
			Kind:       f.Severity,
			Path:       f.Path[0].File,
			Line:       f.Path[0].Line,
			Confidence: f.Confidence,
			Why:        why,
		})
	}
	scope := "every entry point"
	if rep.Scope == "diff" {
		scope = fmt.Sprintf("the entry points that reach %d changed file(s)", len(rep.Changed))
	}
	summary := fmt.Sprintf("%d call path(s) from %d entry point(s) to a sink, walking %s; %d definition(s) visited. "+
		"Leads to inspect, not proven data flows; none is exact.", len(rep.Findings), rep.Sources, scope, rep.VisitedStates)
	if len(rep.Findings) == 0 {
		summary = fmt.Sprintf("No call path to a sink was found from %d entry point(s), walking %s. That is unresolved, "+
			"not clean: see the notes for what was not followed.", rep.Sources, scope)
	}
	// The cached report is shared, so its notes are copied.
	all := append(append([]string(nil), notes...), rep.Blindspots...)
	if rep.Scope == "diff" {
		all = append(all, "Pass scope 'full' to walk every entry point.")
	}
	return s.reply(ctx, call, &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       summary,
		Items:         items,
		Notes:         all,
	})
}
