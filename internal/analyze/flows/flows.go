// Package flows lists, for each entry point of the indexed code, the ordered
// call steps that start there.
//
// An entry point is a function something outside the code calls: a route
// handler, main, or ServeHTTP. From each, the walk follows CALLS edges to a
// fixed depth and records every function it reaches once, in the order a
// depth-first reading of the code would meet them, and groups the steps by the
// community of the file that holds them.
//
// Only edges the index resolved (exact or high confidence) are followed. A
// medium or low edge is a guess, and a flow built on guesses reads as fact; a
// call the walk did not follow is counted instead, so the answer says how much
// it left out. A flow whose walk stopped at the depth bound while a resolved
// call remained is marked truncated. The package reports and never writes.
package flows

import (
	"context"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

const (
	// DefaultDepth is how many call hops a walk follows from an entry point.
	DefaultDepth = 8
	// DefaultEntries is how many entry points are reported unless asked.
	DefaultEntries = 20
	// MaxSteps bounds the steps of one flow; past it the flow is truncated.
	MaxSteps = 400
	// Floor is the weakest confidence a followed edge may have.
	Floor = model.ConfidenceHigh
)

// Node is a definition with the path of its file.
type Node struct {
	ID   int64
	Name string
	File string
	Line int
}

// Graph is the read surface the walk needs. The registry-backed adapter lives
// beside the consumer; a test satisfies it with two maps.
type Graph interface {
	// EntryPoints returns the entry-point definitions, in a stable order.
	EntryPoints(ctx context.Context) ([]Node, error)
	// CallsFrom returns the CALLS edges that start at one of ids.
	CallsFrom(ctx context.Context, ids []int64) ([]model.Edge, error)
	// Nodes returns the definitions of ids, keyed by id.
	Nodes(ctx context.Context, ids []int64) (map[int64]Node, error)
}

// Options bounds a run.
type Options struct {
	// Depth is the most call hops from an entry point. Zero means DefaultDepth.
	Depth int
	// Entries is the most entry points reported. Zero means DefaultEntries.
	Entries int
	// CommunityOf maps a file path to its community id. A file with no
	// community is grouped under "" and reported as unassigned.
	CommunityOf map[string]string
}

// Step is one function reached.
type Step struct {
	Name      string `json:"name"`
	File      string `json:"file"`
	Line      int    `json:"line"`
	Depth     int    `json:"depth"`
	Community string `json:"community,omitempty"`
	// Truncated: the walk stopped here at the depth bound although this
	// function has resolved calls it did not follow.
	Truncated bool `json:"truncated,omitempty"`
}

// Group is the steps of one flow that fall in one community, in walk order.
type Group struct {
	Community string `json:"community,omitempty"`
	Steps     []Step `json:"steps"`
}

// Flow is everything reachable from one entry point.
type Flow struct {
	Entry     Step    `json:"entry"`
	Groups    []Group `json:"groups"`
	Steps     int     `json:"steps"`
	Truncated bool    `json:"truncated"`
	// Unresolved counts calls from the flow's functions left out because the
	// edge was below the floor.
	Unresolved int `json:"unresolved_calls"`
}

// Report is the answer.
type Report struct {
	Flows []Flow `json:"flows"`
	// Total is how many entry points the index has; Omitted how many the
	// Entries bound left out.
	Total   int `json:"entry_points_total"`
	Omitted int `json:"entry_points_omitted"`
	Depth   int `json:"depth"`
}

// Walk builds the flows of g's entry points.
func Walk(ctx context.Context, g Graph, opts Options) (*Report, error) {
	depth := opts.Depth
	if depth <= 0 {
		depth = DefaultDepth
	}
	limit := opts.Entries
	if limit <= 0 {
		limit = DefaultEntries
	}
	entries, err := g.EntryPoints(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[int64]bool{}
	uniq := entries[:0:0]
	for _, e := range entries {
		if !seen[e.ID] {
			seen[e.ID] = true
			uniq = append(uniq, e)
		}
	}
	sort.SliceStable(uniq, func(i, j int) bool {
		if uniq[i].File != uniq[j].File {
			return uniq[i].File < uniq[j].File
		}
		if uniq[i].Line != uniq[j].Line {
			return uniq[i].Line < uniq[j].Line
		}
		return uniq[i].ID < uniq[j].ID
	})
	rep := &Report{Total: len(uniq), Depth: depth, Flows: []Flow{}}
	if len(uniq) > limit {
		rep.Omitted = len(uniq) - limit
		uniq = uniq[:limit]
	}
	w := &walker{ctx: ctx, g: g, depth: depth, comm: opts.CommunityOf}
	for _, e := range uniq {
		f, err := w.flow(e)
		if err != nil {
			return nil, err
		}
		rep.Flows = append(rep.Flows, f)
	}
	return rep, nil
}

type walker struct {
	ctx   context.Context
	g     Graph
	depth int
	comm  map[string]string
}

func (w *walker) step(n Node, depth int) Step {
	return Step{Name: n.Name, File: n.File, Line: n.Line, Depth: depth, Community: w.comm[n.File]}
}

// flow walks depth-first from entry. Each function appears once, at the
// shallowest depth the walk first met it.
func (w *walker) flow(entry Node) (Flow, error) {
	f := Flow{Entry: w.step(entry, 0)}
	visited := map[int64]bool{entry.ID: true}
	var order []Step
	var visit func(n Node, d int) error
	visit = func(n Node, d int) error {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		edges, err := w.g.CallsFrom(w.ctx, []int64{n.ID})
		if err != nil {
			return err
		}
		var next []int64
		for _, e := range edges {
			if e.Kind != model.EdgeCalls || e.SrcID != n.ID {
				continue
			}
			if !e.Confidence.AtLeast(Floor) {
				f.Unresolved++
				continue
			}
			next = append(next, e.DstID)
		}
		idx := len(order) - 1 // position of n's own step, unless n is the entry
		if d >= w.depth {
			fresh := false
			for _, id := range next {
				if !visited[id] {
					fresh = true
				}
			}
			if fresh {
				f.Truncated = true
				if d > 0 {
					order[idx].Truncated = true
				} else {
					f.Entry.Truncated = true
				}
			}
			return nil
		}
		nodes, err := w.g.Nodes(w.ctx, next)
		if err != nil {
			return err
		}
		for _, id := range next {
			if visited[id] {
				continue
			}
			c, ok := nodes[id]
			if !ok {
				continue
			}
			visited[id] = true
			if len(order) >= MaxSteps {
				f.Truncated = true
				return nil
			}
			order = append(order, w.step(c, d+1))
			if err := visit(c, d+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(entry, 0); err != nil {
		return f, err
	}
	f.Steps = len(order)
	byComm := map[string]int{}
	for _, s := range order {
		i, ok := byComm[s.Community]
		if !ok {
			i = len(f.Groups)
			byComm[s.Community] = i
			f.Groups = append(f.Groups, Group{Community: s.Community})
		}
		f.Groups[i].Steps = append(f.Groups[i].Steps, s)
	}
	if f.Groups == nil {
		f.Groups = []Group{}
	}
	return f, nil
}
