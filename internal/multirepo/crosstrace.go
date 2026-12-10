package multirepo

import (
	"sort"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TraceHop is one crossing of a repository boundary on a trace: a client call
// in one member, the route it reaches, and the handler in the other member.
type TraceHop struct {
	Depth      int              `json:"depth"`
	FromMember string           `json:"from_member"`
	FromSymbol string           `json:"from_symbol"`
	FromFile   string           `json:"from_file"`
	FromLine   int              `json:"from_line"`
	Endpoint   string           `json:"endpoint"`
	ToMember   string           `json:"to_member"`
	Handler    string           `json:"handler,omitempty"`
	HandlerAt  string           `json:"handler_file,omitempty"`
	Confidence model.Confidence `json:"confidence"`
	// Note is the edge's own limitation, e.g. no handler was revealed.
	Note string `json:"note,omitempty"`
}

// CrossRepoTrace follows contract links out from member:symbol: the HTTP
// calls the symbol makes, to the routes and handlers they reach in other
// members, and then the calls those handlers make, up to maxDepth crossings.
// It follows only the links in edges (the estate's contract report), so it
// says where a request goes between repositories, not what happens inside
// each. A crossing is never `exact`.
func CrossRepoTrace(edges []CrossRepoEdge, member, symbol string, maxDepth int) []TraceHop {
	if maxDepth <= 0 {
		maxDepth = 3
	}
	type node struct{ member, symbol string }
	seen := map[node]bool{{member, symbol}: true}
	frontier := []node{{member, symbol}}
	var out []TraceHop
	for depth := 1; depth <= maxDepth && len(frontier) > 0; depth++ {
		var next []node
		for _, n := range frontier {
			for _, e := range edges {
				if e.FromMember != n.member || e.FromSymbol != n.symbol {
					continue
				}
				conf := e.Confidence
				if conf == model.ConfidenceExact || conf == "" {
					conf = model.ConfidenceHigh
				}
				out = append(out, TraceHop{Depth: depth, FromMember: e.FromMember, FromSymbol: e.FromSymbol,
					FromFile: e.FromFile, FromLine: e.FromLine, Endpoint: e.ToEndpoint, ToMember: e.ToMember,
					Handler: e.ToHandler, HandlerAt: e.ToHandlerFile, Confidence: conf, Note: e.Note})
				if e.ToHandler != "" {
					h := node{e.ToMember, e.ToHandler}
					if !seen[h] {
						seen[h] = true
						next = append(next, h)
					}
				}
			}
		}
		frontier = next
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Depth != out[j].Depth {
			return out[i].Depth < out[j].Depth
		}
		if out[i].FromMember != out[j].FromMember {
			return out[i].FromMember < out[j].FromMember
		}
		return out[i].FromLine < out[j].FromLine
	})
	return out
}
