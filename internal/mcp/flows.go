package mcp

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/flows"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/communities"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// The flows action: from each entry point (a route handler, main, ServeHTTP),
// the ordered call steps up to a depth, grouped by community. Only resolved
// edges (exact or high) are followed; a flow stopped by the depth bound with
// calls left is marked truncated. It reads the registry and writes nothing.

type flowsArgs struct {
	Name  string // restrict to entry points of this name
	Path  string // restrict to entry points under this path prefix
	Depth int
	Limit int
}

// flowsGraph is one run of the registry as flows.Walk reads it.
type flowsGraph struct {
	reg   *registry.Registry
	runID int64
}

func (g flowsGraph) EntryPoints(ctx context.Context) ([]flows.Node, error) {
	ids, err := g.reg.EdgeTargets(ctx, g.runID, model.EdgeExposes)
	if err != nil {
		return nil, err
	}
	ps, err := g.reg.PlacedSymbols(ctx, g.runID, ids)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"main", "ServeHTTP"} {
		named, err := g.reg.PlacedSymbolsNamed(ctx, g.runID, name)
		if err != nil {
			return nil, err
		}
		ps = append(ps, named...)
	}
	var out []flows.Node
	for _, p := range ps {
		if p.Kind == model.KindFunction || p.Kind == model.KindMethod {
			out = append(out, flowNode(p))
		}
	}
	return out, nil
}

func (g flowsGraph) CallsFrom(ctx context.Context, ids []int64) ([]model.Edge, error) {
	return g.reg.EdgesFrom(ctx, g.runID, ids, model.EdgeCalls)
}

func (g flowsGraph) Nodes(ctx context.Context, ids []int64) (map[int64]flows.Node, error) {
	ps, err := g.reg.PlacedSymbols(ctx, g.runID, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]flows.Node, len(ps))
	for _, p := range ps {
		out[p.ID] = flowNode(p)
	}
	return out, nil
}

func flowNode(p registry.PlacedSymbol) flows.Node {
	return flows.Node{ID: p.ID, Name: p.Name, File: filepath.ToSlash(p.Path), Line: p.Range.Start.Line}
}

func (s *Server) flowsAction(ctx context.Context, req *sdk.CallToolRequest, args flowsArgs) (*sdk.CallToolResult, *Response, error) {
	if args.Depth < 0 || args.Limit < 0 {
		return failWith("invalid_argument", "Pass depth and limit as positive numbers, or omit them.",
			"depth and limit must not be negative")
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}
	// Community membership: every member is wanted, so the per-community
	// listing bound is lifted. A failure leaves the steps ungrouped.
	var notes []string
	commOf := map[string]string{}
	crep, cerr := communities.Detect(ctx, s.deps.Registry, runID, communities.Options{Limit: 1 << 20, Members: 1 << 20})
	switch {
	case cerr != nil:
		notes = append(notes, "Communities could not be computed ("+cerr.Error()+"), so steps are not grouped.")
	case crep.Truncated:
		notes = append(notes, "The file graph is too large to partition, so steps are not grouped by community.")
	default:
		for _, c := range crep.Communities {
			for _, m := range c.Members {
				commOf[m.Path] = c.Label
			}
		}
	}
	depth := args.Depth
	if depth == 0 {
		depth = flows.DefaultDepth
	}
	limit := args.Limit
	if limit == 0 {
		limit = flows.DefaultEntries
	}
	limit = min(limit, max(s.limits.MaxItems/4, 1))
	g := flowsGraph{reg: s.deps.Registry, runID: runID}
	rep, err := flows.Walk(ctx, filteredFlows{g, strings.TrimSpace(args.Name), strings.TrimSpace(args.Path)}, flows.Options{
		Depth: depth, Entries: limit, CommunityOf: commOf,
	})
	if err != nil {
		return failFrom(err, "flows: %v", err)
	}

	resp := &Response{IndexRevision: runID, IndexStatus: status, Notes: notes}
	truncated, steps := 0, 0
	for _, f := range rep.Flows {
		steps += f.Steps
		if f.Truncated {
			truncated++
		}
		why := fmt.Sprintf("%d step(s) in %d %s within %d hop(s)", f.Steps, len(f.Groups), communityWord(len(f.Groups)), rep.Depth)
		if f.Truncated {
			why += "; truncated: calls remain beyond the bound"
		}
		if f.Unresolved > 0 {
			why += fmt.Sprintf("; %d call(s) left out as unresolved", f.Unresolved)
		}
		resp.Items = append(resp.Items, Item{Kind: "flow", Name: f.Entry.Name, Path: f.Entry.File, Line: f.Entry.Line, Why: why})
		for _, grp := range f.Groups {
			names := make([]string, 0, len(grp.Steps))
			for _, st := range grp.Steps {
				n := fmt.Sprintf("%s (%s:%d)", st.Name, st.File, st.Line)
				if st.Truncated {
					n += " [truncated]"
				}
				names = append(names, n)
			}
			label := grp.Community
			if label == "" {
				label = "no community"
			}
			resp.Items = append(resp.Items, Item{
				Kind: "flow_group", Name: label, Path: grp.Steps[0].File, Line: grp.Steps[0].Line,
				Confidence: string(flows.Floor),
				Why:        "in order from " + f.Entry.Name + ": " + strings.Join(names, " -> "),
			})
		}
	}
	resp.Summary = fmt.Sprintf("%d flow(s) from %d entry point(s) (%d in the index), %d step(s) followed over resolved calls only.",
		len(rep.Flows), len(rep.Flows), rep.Total, steps)
	if len(rep.Flows) == 0 {
		resp.Summary = "No entry point (route handler, main, ServeHTTP) was found. That is not proof there are none; see the notes."
	}
	resp.Notes = append(resp.Notes,
		"Only calls resolved at high or exact confidence are followed; a flow can be shorter than the code's real one wherever a call was not bound.",
		"Entry points are route handlers, functions named main and ServeHTTP; CLI commands and background jobs registered by other means are not found.")
	if rep.Omitted > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf("%d more entry point(s) were not walked; pass name or path, or raise limit.", rep.Omitted))
	}
	if truncated > 0 {
		resp.markTruncated(fmt.Sprintf("%d flow(s) stopped at the depth bound of %d with calls left", truncated, rep.Depth))
	}
	return s.reply(ctx, req, resp)
}

// filteredFlows narrows the entry points to a name or path prefix.
type filteredFlows struct {
	flowsGraph
	name, prefix string
}

func (f filteredFlows) EntryPoints(ctx context.Context) ([]flows.Node, error) {
	all, err := f.flowsGraph.EntryPoints(ctx)
	if err != nil || (f.name == "" && f.prefix == "") {
		return all, err
	}
	var out []flows.Node
	for _, n := range all {
		if (f.name == "" || n.Name == f.name) && strings.HasPrefix(n.File, f.prefix) {
			out = append(out, n)
		}
	}
	return out, nil
}

// communityWord is "community" or "communities", as n needs.
func communityWord(n int) string {
	if n == 1 {
		return "community"
	}
	return "communities"
}
