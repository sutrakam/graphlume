package taint

import (
	"context"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Graph is the index as the analysis reads it: a frontier at a time, so a
// walk reads the definitions and calls its entry points reach and nothing
// else. Every list it returns is in a stable order for the same index.
type Graph interface {
	// ExposedDefinitions returns the ids of the definitions a route's
	// EXPOSES edge points at.
	ExposedDefinitions(ctx context.Context) ([]int64, error)
	// DefinitionsNamed returns the definitions named exactly name.
	DefinitionsNamed(ctx context.Context, name string) ([]Definition, error)
	// Definitions returns the definitions of ids the index holds; an id that
	// is not one (or is a file's own row) is absent.
	Definitions(ctx context.Context, ids []int64) ([]Definition, error)
	// DefinitionsIn returns every definition in files.
	DefinitionsIn(ctx context.Context, files []string) ([]Definition, error)
	// EdgesFrom and EdgesInto return the edges of the given kinds that start
	// at, or end at, one of ids.
	EdgesFrom(ctx context.Context, ids []int64, kinds ...model.EdgeKind) ([]model.Edge, error)
	EdgesInto(ctx context.Context, ids []int64, kinds ...model.EdgeKind) ([]model.Edge, error)
	// CallSitesIn returns the calls in files named one of names (see
	// SinkNames), bound to a definition or not.
	CallSitesIn(ctx context.Context, files, names []string) ([]CallSite, error)
}

// Definition is a definition with the path of its file.
type Definition struct {
	model.Symbol
	File string
}

// Scope is which entry points a walk starts from.
type Scope struct {
	// Changed is the files changed since the index was taken (or that the
	// caller names). Empty means every entry point in the index.
	Changed []string
}

// maxAffected bounds how many definitions a diff-scoped walk visits through
// callers looking for the entry points that reach a change. A change to a
// helper everything calls reaches most of the index; past this, walking
// every entry point is no more work and says what it covered plainly.
const maxAffected = 50_000

// entryPoints returns every entry point in the index: a callable definition a
// route is bound to, or a callable named ServeHTTP, in id order.
func entryPoints(ctx context.Context, g Graph) ([]int64, error) {
	ids, err := g.ExposedDefinitions(ctx)
	if err != nil {
		return nil, err
	}
	defs, err := g.Definitions(ctx, sortedUniqueIDs(ids))
	if err != nil {
		return nil, err
	}
	serve, err := g.DefinitionsNamed(ctx, "ServeHTTP")
	if err != nil {
		return nil, err
	}
	seen := map[int64]bool{}
	var out []int64
	for _, d := range append(defs, serve...) {
		if callable(d.Kind) && !seen[d.ID] {
			seen[d.ID] = true
			out = append(out, d.ID)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// affected is what affectedEntries found.
type affected struct {
	entries   []int64  // in id order
	unindexed []string // changed files with no definition in the index
	overflow  bool     // more than maxAffected definitions reached; entries is unset
}

// affectedEntries returns the entry points that reach a definition in one of
// changed within depth CALLS hops: walked backwards from the changed files'
// definitions over CALLS edges, an entry point is a definition reached that a
// route is bound to, or that is named ServeHTTP. A route declared in a
// changed file makes the handler it is bound to an entry point too.
//
// It is the set the forward walk would visit the change from, and no
// smaller: a forward walk from any other entry point cannot reach a changed
// definition within depth, so its findings are those of an unchanged
// path. It ignores sanitizers and budgets, which cut a walk short, so it
// may name an entry point whose walk then never reaches the change.
func affectedEntries(ctx context.Context, g Graph, changed []string, depth int, onLevel func(level, nodes int)) (affected, error) {
	var aff affected
	defs, err := g.DefinitionsIn(ctx, changed)
	if err != nil {
		return aff, err
	}
	inFile := map[string]bool{}
	for _, d := range defs {
		inFile[d.File] = true
	}
	for _, f := range changed {
		if !inFile[f] {
			aff.unindexed = append(aff.unindexed, f)
		}
	}

	reached := map[int64]bool{}
	candidates := map[int64]bool{} // bound to a route, or named ServeHTTP
	var frontier []int64
	for _, d := range defs {
		if !reached[d.ID] {
			reached[d.ID] = true
			frontier = append(frontier, d.ID)
		}
		if d.Name == "ServeHTTP" {
			candidates[d.ID] = true
		}
	}
	sort.Slice(frontier, func(i, j int) bool { return frontier[i] < frontier[j] })
	routes, err := g.EdgesFrom(ctx, frontier, model.EdgeExposes)
	if err != nil {
		return aff, err
	}
	for _, e := range routes {
		candidates[e.DstID] = true
	}

	for level := 0; len(frontier) > 0; level++ {
		if err := ctx.Err(); err != nil {
			return aff, err
		}
		kinds := []model.EdgeKind{model.EdgeExposes}
		if level < depth {
			kinds = append(kinds, model.EdgeCalls)
		}
		edges, err := g.EdgesInto(ctx, frontier, kinds...)
		if err != nil {
			return aff, err
		}
		var callers []int64
		for _, e := range edges {
			switch {
			case e.Kind == model.EdgeExposes:
				candidates[e.DstID] = true
			case !reached[e.SrcID]:
				reached[e.SrcID] = true
				callers = append(callers, e.SrcID)
			}
		}
		if onLevel != nil {
			onLevel(level+1, len(reached))
		}
		if len(reached) > maxAffected {
			return affected{overflow: true}, nil
		}
		sort.Slice(callers, func(i, j int) bool { return callers[i] < callers[j] })
		// A caller that is no definition (a file's top-level code) is on no
		// path from an entry point, so the walk goes no further through it.
		next, err := g.Definitions(ctx, callers)
		if err != nil {
			return aff, err
		}
		frontier = frontier[:0]
		for _, d := range next {
			frontier = append(frontier, d.ID)
			if d.Name == "ServeHTTP" {
				candidates[d.ID] = true
			}
		}
	}

	ids := make([]int64, 0, len(candidates))
	for id := range candidates {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	cands, err := g.Definitions(ctx, ids)
	if err != nil {
		return aff, err
	}
	for _, d := range cands {
		if callable(d.Kind) {
			aff.entries = append(aff.entries, d.ID)
		}
	}
	return aff, nil
}

// subgraph is what a walk from its sources can visit: the definitions within
// depth CALLS hops of one, the CALLS edges out of each of those, the call
// sites named like a sink in their files, and those files' callables.
type subgraph struct {
	sources []int64
	syms    map[int64]Definition
	adj     map[int64][]model.Edge
	sites   []CallSite
	byFile  map[string][]model.Symbol // callables, to find the one a site is in
}

// load reads sources' subgraph, one frontier at a time from all sources at
// once, so each definition's calls are read once per call however many
// entry points reach it.
//
// One walk visits a definition at its distance from that walk's source,
// never nearer than its distance from the nearest source, so everything a
// walk expands (any definition nearer than depth) is in the subgraph with
// its calls, and so is everything those calls reach. The definitions at
// depth have their calls read too, though not their targets, so a walk can
// say a path went on past the depth cap.
func load(ctx context.Context, g Graph, sources []int64, depth int, siteNames []string, onLevel func(level, nodes int)) (subgraph, error) {
	sg := subgraph{sources: sources, syms: map[int64]Definition{}, adj: map[int64][]model.Edge{}, byFile: map[string][]model.Symbol{}}
	defs, err := g.Definitions(ctx, sources)
	if err != nil {
		return sg, err
	}
	asked := map[int64]bool{}
	var frontier []int64
	for _, d := range defs {
		sg.syms[d.ID] = d
		asked[d.ID] = true
		frontier = append(frontier, d.ID)
	}
	for _, id := range sources {
		asked[id] = true
	}
	for level := 0; level <= depth && len(frontier) > 0; level++ {
		if err := ctx.Err(); err != nil {
			return sg, err
		}
		edges, err := g.EdgesFrom(ctx, frontier, model.EdgeCalls)
		if err != nil {
			return sg, err
		}
		var targets []int64
		for _, e := range edges {
			sg.adj[e.SrcID] = append(sg.adj[e.SrcID], e)
			if !asked[e.DstID] {
				asked[e.DstID] = true
				targets = append(targets, e.DstID)
			}
		}
		if onLevel != nil {
			onLevel(level+1, len(sg.syms))
		}
		if level == depth {
			break
		}
		sort.Slice(targets, func(i, j int) bool { return targets[i] < targets[j] })
		next, err := g.Definitions(ctx, targets)
		if err != nil {
			return sg, err
		}
		frontier = frontier[:0]
		for _, d := range next {
			sg.syms[d.ID] = d
			frontier = append(frontier, d.ID)
		}
	}
	// Sorted so the walk, and so the findings, are the same on every run.
	for id := range sg.adj {
		es := sg.adj[id]
		sort.SliceStable(es, func(i, j int) bool { return es[i].DstID < es[j].DstID })
	}

	files := make([]string, 0, len(sg.syms))
	seen := map[string]bool{}
	for _, d := range sg.syms {
		if !seen[d.File] {
			seen[d.File] = true
			files = append(files, d.File)
		}
	}
	sort.Strings(files)
	if sg.sites, err = g.CallSitesIn(ctx, files, siteNames); err != nil {
		return sg, err
	}
	var siteFiles []string
	seen = map[string]bool{}
	for _, cs := range sg.sites {
		if !seen[cs.File] {
			seen[cs.File] = true
			siteFiles = append(siteFiles, cs.File)
		}
	}
	sort.Strings(siteFiles)
	inSiteFiles, err := g.DefinitionsIn(ctx, siteFiles)
	if err != nil {
		return sg, err
	}
	for _, d := range inSiteFiles {
		if callable(d.Kind) {
			sg.byFile[d.File] = append(sg.byFile[d.File], d.Symbol)
		}
	}
	return sg, nil
}

func sortedUnique(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	n := 0
	for i, s := range out {
		if i == 0 || s != out[n-1] {
			out[n] = s
			n++
		}
	}
	return out[:n]
}

func sortedUniqueIDs(in []int64) []int64 {
	out := append([]int64(nil), in...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	n := 0
	for i, id := range out {
		if i == 0 || id != out[n-1] {
			out[n] = id
			n++
		}
	}
	return out[:n]
}
