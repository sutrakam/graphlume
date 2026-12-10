package mcp

import (
	"context"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// maxCrossDepth bounds how many repository crossings one trace follows.
const maxCrossDepth = 6

// traceAcrossRepos answers trace when member names an estate member: it
// follows the contract links out of member:from (a client call, then the
// route it reaches, then the handler in the other repository, and the calls
// that handler makes in turn). It reports crossings only: what happens
// inside a repository between two crossings is that repository's own trace.
func (s *Server) traceAcrossRepos(ctx context.Context, req *sdk.CallToolRequest, args pathArgs) (*sdk.CallToolResult, *Response, error) {
	if s.deps.Estate == nil {
		return failWith("unsupported",
			"Start the server with 'graphlume serve --estate <file>', or set estate: in your user config.",
			"no estate is configured for this server")
	}
	from, member := strings.TrimSpace(args.From), strings.TrimSpace(args.Member)
	if from == "" {
		return failWith("invalid_argument", "Pass from, the function in member that makes the call.", "from must not be empty")
	}
	depth := args.MaxDepth
	switch {
	case depth < 0:
		return failWith("invalid_argument", "Pass max_depth as a positive number of crossings, or omit it.", "max_depth must not be negative")
	case depth == 0:
		depth = 3
	case depth > maxCrossDepth:
		depth = maxCrossDepth
	}
	rep, err := s.deps.Estate.Links(ctx)
	if err != nil {
		return failFrom(err, "estate links: %v", err)
	}
	hops := multirepo.CrossRepoTrace(rep.Edges, member, from, depth)
	if to := strings.TrimSpace(args.To); to != "" {
		hops = hopsToward(hops, to)
	}

	items := make([]Item, 0, len(hops))
	for _, h := range hops {
		name := h.FromMember + ":" + h.FromSymbol + " -> " + h.Endpoint + " -> " + h.ToMember + ":" + h.Handler
		if h.Handler == "" {
			name = h.FromMember + ":" + h.FromSymbol + " -> " + h.Endpoint + " -> " + h.ToMember
		}
		items = append(items, Item{Kind: "crossing", Name: name, Path: h.FromFile, Line: h.FromLine,
			Confidence: crossingConfidence(h.Confidence),
			Why:        fmt.Sprintf("crossing %d over an HTTP contract link", h.Depth) + noteSuffix(h.Note)})
	}
	resp := &Response{IndexStatus: estateStatus, Provenance: estateProvenance(),
		Summary: fmt.Sprintf("%d repository crossing(s) from %s:%s, up to %d deep.", len(hops), member, from, depth)}
	resp.Notes = append(resp.Notes,
		"Each crossing is matched by route, never proven: none is exact. Only crossings are listed; follow a handler inside its own repository with trace there.")
	if len(hops) == 0 {
		resp.Notes = append(resp.Notes, "No contract link leaves "+member+":"+from+". Check the symbol is the function that holds the call, as the estate tool's 'links' lists it.")
	}
	resp.Items = items
	return s.reply(ctx, req, resp)
}

func noteSuffix(n string) string {
	if n == "" {
		return ""
	}
	return ": " + n
}

// hopsToward keeps the hops on a route that ends at a handler or symbol
// named to: those whose handler is it, and the crossings that led there.
func hopsToward(hops []multirepo.TraceHop, to string) []multirepo.TraceHop {
	want := map[string]bool{}
	for i := len(hops) - 1; i >= 0; i-- {
		h := hops[i]
		if h.Handler == to || want[h.ToMember+":"+h.Handler] {
			want[h.FromMember+":"+h.FromSymbol] = true
		}
	}
	var out []multirepo.TraceHop
	for _, h := range hops {
		if h.Handler == to || want[h.ToMember+":"+h.Handler] {
			out = append(out, h)
		}
	}
	return out
}
