package mcp

import (
	"cmp"
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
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
