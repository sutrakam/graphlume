package mcp

import (
	"cmp"
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// BoundaryReport says where a route search stopped at a call the index could
// not bind (dynamic dispatch, an untyped receiver). It adds no edge: a
// candidate is a definition sharing the call's name, listed so the reader
// knows where to look, never a claim that the call goes there.
type BoundaryReport struct {
	// Sites are the unbound calls inside the region reachable from the start,
	// nearest first.
	Sites []DispatchSite `json:"sites"`
	// NotFollowed is how many candidate targets, over all sites, no route was
	// searched through.
	NotFollowed int `json:"paths_not_followed"`
	// Truncated says the reachable region or the site list was cut short.
	Truncated bool `json:"truncated,omitempty"`
}

// DispatchSite is one unbound call in the reachable region.
type DispatchSite struct {
	In       string `json:"in"`
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Call     string `json:"call"`
	Receiver string `json:"receiver,omitempty"`
	// Candidates are definitions named Call, shortlisted by the receiver text
	// when it names one of them (Keyed), else the first few by path.
	Candidates []string `json:"candidates,omitempty"`
	// CandidateCount is every definition of that name, shortlisted or not.
	CandidateCount int  `json:"candidate_count"`
	Keyed          bool `json:"keyed,omitempty"`
}

const (
	boundaryRegionNodes = 500
	boundarySites       = 10
	boundaryCandidates  = 5
)

// boundaryReport reads the region reachable from `from` and reports its
// unbound calls. It returns nil when there are none, or on any read failure:
// the report is extra evidence on an answer that already stands.
func (s *Server) boundaryReport(ctx context.Context, runID, from int64, depth int, kinds []model.EdgeKind, minConf model.Confidence) *BoundaryReport {
	res, err := s.deps.Graph.Traverse(ctx, graph.Query{
		Roots: []int64{from}, Kinds: kinds, MinConfidence: minConf,
		MaxDepth: depth, MaxNodes: boundaryRegionNodes, Direction: graph.Outgoing,
	})
	if err != nil {
		return nil
	}
	ids := make([]int64, 0, len(res.Nodes))
	for _, n := range res.Nodes {
		ids = append(ids, n.SymbolID)
	}
	sites, err := s.deps.Registry.UnboundCallSitesWithin(ctx, runID, ids, boundarySites+1)
	if err != nil || len(sites) == 0 {
		return nil
	}
	rep := &BoundaryReport{Truncated: res.Truncated}
	if len(sites) > boundarySites {
		sites, rep.Truncated = sites[:boundarySites], true
	}
	depthOf := make(map[int64]int, len(res.Nodes))
	for _, n := range res.Nodes {
		depthOf[n.SymbolID] = n.Depth
	}
	sort.SliceStable(sites, func(i, j int) bool { return depthOf[sites[i].SymbolID] < depthOf[sites[j].SymbolID] })
	owners, err := s.deps.Registry.SymbolsByIDs(ctx, runID, ids)
	if err != nil {
		return nil
	}
	for _, c := range sites {
		defs, err := s.deps.Registry.FindSymbolsByName(ctx, runID, c.Name, "", 50)
		if err != nil {
			continue
		}
		defs = callableOnly(defs)
		owner := owners[c.SymbolID]
		site := DispatchSite{In: cmp.Or(owner.FQN, owner.Name), Path: c.Path, Line: c.Line,
			Call: c.Name, Receiver: c.Receiver, CandidateCount: len(defs)}
		short, keyed := shortlistByKey(defs, c.Receiver)
		site.Keyed = keyed
		for _, d := range short {
			site.Candidates = append(site.Candidates, fmt.Sprintf("%s (%s:%d)", cmp.Or(d.FQN, d.Name), d.FilePath, d.StartLine))
		}
		rep.NotFollowed += len(defs)
		rep.Sites = append(rep.Sites, site)
	}
	return rep
}

func callableOnly(defs []registry.SymbolHit) []registry.SymbolHit {
	var out []registry.SymbolHit
	for _, d := range defs {
		if d.Kind == "function" || d.Kind == "method" {
			out = append(out, d)
		}
	}
	return out
}

// shortlistByKey narrows defs by the receiver text when it appears in a
// definition's qualified name (case-insensitively): `alpha.Run()` keys
// `svc.Alpha.Run`. With no key, or none matching, the first few by path.
func shortlistByKey(defs []registry.SymbolHit, receiver string) ([]registry.SymbolHit, bool) {
	key := strings.ToLower(strings.TrimSpace(receiver))
	if key != "" {
		var keyed []registry.SymbolHit
		for _, d := range defs {
			if strings.Contains(strings.ToLower(d.FQN), key) {
				keyed = append(keyed, d)
			}
		}
		if len(keyed) > 0 {
			return keyed[:min(len(keyed), boundaryCandidates)], true
		}
	}
	return defs[:min(len(defs), boundaryCandidates)], false
}

// boundaryNotes renders the report as notes, so a client that reads text sees
// what a client that reads the field sees.
func boundaryNotes(rep *BoundaryReport) []string {
	var out []string
	for _, st := range rep.Sites {
		how := "first by path"
		if st.Keyed {
			how = "shortlisted by the receiver"
		}
		line := fmt.Sprintf("Route stops at an unbound call to %s at %s:%d in %s; %d definition(s) of that name, none followed",
			st.Call, st.Path, st.Line, st.In, st.CandidateCount)
		if len(st.Candidates) > 0 {
			line += fmt.Sprintf(" (%s: %s)", how, strings.Join(st.Candidates, ", "))
		}
		out = append(out, line+". No edge was assumed.")
	}
	if rep.Truncated {
		out = append(out, "The reachable region or the site list was cut short; more unbound calls may exist.")
	}
	return out
}

// RouteSummary is what a trace knows about its routes beyond the ones listed.
type RouteSummary struct {
	// Routes is how many shortest routes tie, counted up to a limit.
	Routes int `json:"routes"`
	// Shown is how many of them are listed.
	Shown int `json:"shown"`
	// Confidence is the weakest hop of the best of the routes considered: a
	// route is no stronger than its weakest hop, and the strongest tied route
	// is the one that speaks for the answer.
	Confidence string `json:"confidence,omitempty"`
	// Capped says a search limit was reached, so Routes may undercount.
	Capped bool `json:"capped,omitempty"`
	// Shorter is set when the listed routes are not the shortest: shorter
	// ones exist, each with a weaker hop than any listed route has.
	Shorter *ShorterRoutes `json:"shorter_weaker,omitempty"`
}

// ShorterRoutes describes the shorter, weaker routes a trace passed over for
// a stronger one.
type ShorterRoutes struct {
	// Hops is the length of those routes.
	Hops int `json:"hops"`
	// Routes is how many tie at that length, counted up to a limit.
	Routes int `json:"routes"`
	// Confidence is the weakest hop of the strongest of them.
	Confidence string `json:"confidence"`
}

// routePool is how many tied routes are read and ranked; Routes may be larger.
const routePool = 20

type rankedRoute struct {
	path   []int64
	weak   int // rank of the weakest hop; 0 when no hop could be read
	weakC  model.Confidence
	stubs  int
	origin int
}

// rankRoutes orders routes so a clean, strong one comes first: fewer
// intermediate stubs (symbols with no source of their own), then a stronger
// weakest hop, then the search's own order. It returns the routes in that
// order, the confidence of the best, and the names of the stub nodes met.
func (s *Server) rankRoutes(ctx context.Context, runID int64, paths [][]int64, kinds []model.EdgeKind) ([]rankedRoute, map[int64]string) {
	var ids []int64
	seen := map[int64]bool{}
	for _, p := range paths {
		for _, id := range p {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	syms, _ := s.deps.Registry.SymbolsByIDs(ctx, runID, ids)
	stubNames := map[int64]string{}
	for id, h := range syms {
		if h.Source == string(model.SourceExternal) || h.FilePath == "" {
			stubNames[id] = cmp.Or(h.FQN, h.Name)
		}
	}
	out := make([]rankedRoute, len(paths))
	for i, p := range paths {
		r := rankedRoute{path: p, origin: i}
		for hi := 0; hi+1 < len(p); hi++ {
			if hi > 0 {
				if _, ok := stubNames[p[hi]]; ok {
					r.stubs++
				}
			}
			c, ok := s.hopConfidence(ctx, runID, p[hi], p[hi+1], kinds)
			if ok && (r.weak == 0 || c.Rank() < r.weak) {
				r.weak, r.weakC = c.Rank(), c
			}
		}
		out[i] = r
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].stubs != out[j].stubs {
			return out[i].stubs < out[j].stubs
		}
		return out[i].weak > out[j].weak
	})
	return out, stubNames
}

// hopConfidence is the confidence of the edge a route steps along, reading an
// interface step from the implementer's own edge as hopItem does.
func (s *Server) hopConfidence(ctx context.Context, runID, src, dst int64, kinds []model.EdgeKind) (model.Confidence, bool) {
	e, ok, err := s.hopEdge(ctx, runID, src, dst, kinds)
	if err != nil {
		return "", false
	}
	if !ok {
		back, found, berr := s.deps.Registry.EdgeBetween(ctx, runID, dst, src)
		if berr != nil || !found {
			return "", false
		}
		e = back
	}
	return model.Confidence(e.Confidence), true
}

// hopEdgeScan bounds the outgoing edges read to find a hop of given kinds.
const hopEdgeScan = 1000

// hopEdge is the edge a route steps along from src to dst: the strongest one
// of the kinds the search followed. With no kinds that is the strongest of
// any kind. A search limited to CALLS was rendered and graded from a
// REFERENCES edge between the same two symbols, so a medium call read as an
// exact, proven route (E2E D13).
func (s *Server) hopEdge(ctx context.Context, runID, src, dst int64, kinds []model.EdgeKind) (registry.EdgeHit, bool, error) {
	if len(kinds) == 0 {
		return s.deps.Registry.EdgeBetween(ctx, runID, src, dst)
	}
	want := make([]string, len(kinds))
	for i, k := range kinds {
		want[i] = string(k)
	}
	out, _, err := s.deps.Registry.EdgePage(ctx, runID, src, false, hopEdgeScan, 0, registry.EdgeFilter{Kinds: want})
	if err != nil {
		return registry.EdgeHit{}, false, err
	}
	var best registry.EdgeHit
	found := false
	for _, e := range out {
		if e.DstID == dst && (!found || model.Confidence(e.Confidence).Rank() > model.Confidence(best.Confidence).Rank()) {
			best, found = e, true
		}
	}
	if !found && len(out) == hopEdgeScan {
		// A hub with more edges than were read: the strongest of any kind is
		// a better answer than none.
		return s.deps.Registry.EdgeBetween(ctx, runID, src, dst)
	}
	return best, found, nil
}
