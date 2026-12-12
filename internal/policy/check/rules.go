package check

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/arch"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/architecture"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// depEdge is one dependency of the index with its two ends placed in files,
// kept small: an index has hundreds of thousands of them. Files and
// packages are interned (see depGraph), so the rules compare and memoise
// integers, not strings.
type depEdge struct {
	SrcID, DstID int64
	Kind         model.EdgeKind
	Confidence   model.Confidence
	rank         int // Confidence.Rank(), computed once
	// srcName and dstName are set by the general read. The joined read
	// leaves them empty and names are read for reported edges only
	// (depGraph.needNames); srcTop marks a file's top-level code, named by
	// its path.
	srcName, dstName string
	srcTop           bool
	// srcFile and dstFile index depGraph.files; srcDir and dstDir index
	// depGraph.dirs, the files' packages (directories).
	srcFile, dstFile int
	srcDir, dstDir   int
	srcLine          int
	// path and line are where the dependency is written: the edge's own
	// evidence, else the start of the definition it comes from.
	path string
	line int
}

func (e *depEdge) where() (string, int) { return e.path, e.line }

// edgeBefore is the one total order on dependencies: where they are written,
// then their ends, kind and strength. Total, so sorting by it is
// deterministic whatever order the index returned them in.
func edgeBefore(a, b *depEdge) bool {
	switch {
	case a.path != b.path:
		return a.path < b.path
	case a.line != b.line:
		return a.line < b.line
	case a.SrcID != b.SrcID:
		return a.SrcID < b.SrcID
	case a.DstID != b.DstID:
		return a.DstID < b.DstID
	case a.Kind != b.Kind:
		return a.Kind < b.Kind
	}
	return a.rank > b.rank
}

// atLeast is Confidence.AtLeast on the precomputed rank.
func (e *depEdge) atLeast(floor int) bool { return e.rank >= floor && e.rank > 0 }

// depGraph is the index read once per evaluation for the rules that walk
// the whole graph (max_out_degree, forbid_edge, acyclic_packages).
type depGraph struct {
	edges []depEdge
	files []string // interned file paths
	dirs  []string // interned package paths
	// lookup reads symbol names by id; nil when the edges carry their names.
	lookup func(ids []int64) (map[int64]string, error)
	names  map[int64]string
}

// needNames reads, with one lookup, the names of the given edges' ends that
// are not named yet: ends already in g.names and top-level sources (named by
// their file's path) are skipped, and it does nothing when the edges carry
// their names (lookup is nil). A rule calls it for the edges it reports,
// before naming them. A requested symbol the lookup does not return was
// removed from the index after the graph was read, and is an error.
func (g *depGraph) needNames(es []*depEdge) error {
	if g.lookup == nil {
		return nil
	}
	var ids []int64
	for _, e := range es {
		if _, ok := g.names[e.SrcID]; !ok && !e.srcTop {
			ids = append(ids, e.SrcID)
		}
		if _, ok := g.names[e.DstID]; !ok {
			ids = append(ids, e.DstID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	got, err := g.lookup(ids)
	if err != nil {
		return err
	}
	if g.names == nil {
		g.names = make(map[int64]string, len(got))
	}
	for _, id := range ids {
		n, ok := got[id]
		if !ok {
			return fmt.Errorf("symbol %d is no longer in the index; it changed during the check", id)
		}
		g.names[id] = n
	}
	return nil
}

// srcNameOf is the name of an edge's source: its file's path for top-level
// code, as the general read names it.
func (g *depGraph) srcNameOf(e *depEdge) string {
	switch {
	case e.srcTop:
		return g.files[e.srcFile]
	case g.lookup == nil:
		return e.srcName
	}
	return g.names[e.SrcID]
}

// dstNameOf is the name of an edge's target.
func (g *depGraph) dstNameOf(e *depEdge) string {
	if g.lookup == nil {
		return e.dstName
	}
	return g.names[e.DstID]
}

// memo answers a yes-or-no question about interned strings once each.
type memo struct {
	known, value []bool
	ask          func(string) bool
	of           []string
}

func newMemo(of []string, ask func(string) bool) *memo {
	return &memo{known: make([]bool, len(of)), value: make([]bool, len(of)), ask: ask, of: of}
}

func (m *memo) get(i int) bool {
	if !m.known[i] {
		m.known[i], m.value[i] = true, m.ask(m.of[i])
	}
	return m.value[i]
}

var dependencyKinds = func() map[model.EdgeKind]bool {
	m := map[model.EdgeKind]bool{}
	for _, k := range policy.DependencyKinds {
		m[model.EdgeKind(k)] = true
	}
	return m
}()

// dependencyEdgeSource is the registry's integer read of the dependency
// edges, with file paths and names read on their own.
type dependencyEdgeSource interface {
	DependencyEdgeRefs(ctx context.Context, runID int64, kinds []string) ([]registry.DependencyEdgeRef, error)
	FilePaths(ctx context.Context, runID int64) (map[int64]string, error)
	SymbolNames(ctx context.Context, ids []int64) (map[int64]string, error)
}

// loadDepGraph reads the dependency edges of the run, top-level ones (a
// file's own imports and calls) included. They are in the registry's order;
// every rule sorts what it reports (see edgeBefore), which is far cheaper
// than sorting every edge of a large index.
func loadDepGraph(ctx context.Context, reg Registry, runID int64) (*depGraph, error) {
	if ds, ok := reg.(dependencyEdgeSource); ok {
		return loadDepGraphJoined(ctx, reg, ds, runID)
	}
	files, err := reg.Files(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("read files: %w", err)
	}
	symbols, err := reg.Symbols(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("read symbols: %w", err)
	}
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("read edges: %w", err)
	}

	g := &depGraph{edges: make([]depEdge, 0, len(edges))}
	fileIdx := map[string]int{}
	dirIdx := map[string]int{}
	var fileDir []int
	intern := func(p string) int {
		if i, ok := fileIdx[p]; ok {
			return i
		}
		d := path.Dir(p)
		di, ok := dirIdx[d]
		if !ok {
			di = len(g.dirs)
			dirIdx[d] = di
			g.dirs = append(g.dirs, d)
		}
		i := len(g.files)
		fileIdx[p] = i
		g.files = append(g.files, p)
		fileDir = append(fileDir, di)
		return i
	}
	fileOf := make(map[int64]int, len(files))
	for _, f := range files {
		if p := filepath.ToSlash(f.Path); p != "" {
			fileOf[f.ID] = intern(p)
		}
	}
	type symInfo struct {
		name string
		file int // -1: not in a known file
		line int
	}
	syms := make(map[int64]symInfo, len(symbols))
	for _, s := range symbols {
		fi, ok := fileOf[s.FileID]
		if !ok {
			fi = -1
		}
		syms[s.ID] = symInfo{s.Name, fi, s.Range.Start.Line}
	}

	add := func(e model.Edge, src symInfo) {
		if !dependencyKinds[e.Kind] || src.file < 0 {
			return
		}
		dst, ok := syms[e.DstID]
		if !ok || dst.file < 0 {
			return
		}
		d := depEdge{SrcID: e.SrcID, DstID: e.DstID, Kind: e.Kind, Confidence: e.Confidence, rank: e.Confidence.Rank(),
			srcName: src.name, dstName: dst.name, srcFile: src.file, dstFile: dst.file,
			srcDir: fileDir[src.file], dstDir: fileDir[dst.file], srcLine: src.line,
			path: filepath.ToSlash(e.Evidence.FilePath), line: e.Evidence.Range.Start.Line}
		if d.path == "" {
			d.path, d.line = g.files[src.file], src.line
		}
		g.edges = append(g.edges, d)
	}
	for _, e := range edges {
		src, ok := syms[e.SrcID]
		if !ok {
			continue
		}
		add(e, src)
	}
	if tl, ok := reg.(architecture.TopLevelSource); ok {
		top, err := tl.TopLevelEdges(ctx, runID)
		if err != nil {
			return nil, fmt.Errorf("read top-level edges: %w", err)
		}
		for _, t := range top {
			p := filepath.ToSlash(t.CallerPath)
			if p == "" {
				continue
			}
			add(t.Edge, symInfo{name: p, file: intern(p)})
		}
	}
	return g, nil
}

// loadDepGraphJoined is loadDepGraph from the registry's integer read: every
// edge as ids and lines, every path once, and names only for what a rule
// reports.
func loadDepGraphJoined(ctx context.Context, reg Registry, ds dependencyEdgeSource, runID int64) (*depGraph, error) {
	refs, err := ds.DependencyEdgeRefs(ctx, runID, policy.DependencyKinds)
	if err != nil {
		return nil, fmt.Errorf("read dependency edges: %w", err)
	}
	paths, err := ds.FilePaths(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("read file paths: %w", err)
	}
	return buildDepGraph(refs, paths, func(ids []int64) (map[int64]string, error) { return ds.SymbolNames(ctx, ids) }), nil
}

// buildDepGraph is the dependency graph of the given edges, with their files'
// paths from paths: an edge with an end in a file paths does not hold, or
// holds as "", is left out. lookup reads names for the edges a rule reports
// (nil: the edges are never named). The whole graph (loadDepGraphJoined) and
// the parts the summaries read on demand (graphSource) are both built here,
// so an edge is placed, and where it is written chosen, the same way in both.
func buildDepGraph(refs []registry.DependencyEdgeRef, paths map[int64]string, lookup func([]int64) (map[int64]string, error)) *depGraph {
	g := &depGraph{edges: make([]depEdge, 0, len(refs)), lookup: lookup}
	fileIdx := map[int64]int{}
	dirIdx := map[string]int{}
	var fileDir []int
	intern := func(fid int64) (int, bool) {
		if i, ok := fileIdx[fid]; ok {
			return i, true
		}
		p := filepath.ToSlash(paths[fid])
		if p == "" {
			return 0, false
		}
		d := path.Dir(p)
		di, ok := dirIdx[d]
		if !ok {
			di = len(g.dirs)
			dirIdx[d] = di
			g.dirs = append(g.dirs, d)
		}
		i := len(g.files)
		fileIdx[fid] = i
		g.files = append(g.files, p)
		fileDir = append(fileDir, di)
		return i, true
	}
	for _, e := range refs {
		sf, ok1 := intern(e.SrcFileID)
		df, ok2 := intern(e.DstFileID)
		if !ok1 || !ok2 {
			continue
		}
		srcLine := e.SrcLine
		if e.SrcTopLevel {
			// A file's top level has no line of its own, as loadDepGraph
			// reads it; srcNameOf names it by its path.
			srcLine = 0
		}
		d := depEdge{SrcID: e.SrcID, DstID: e.DstID, Kind: e.Kind, Confidence: e.Confidence, rank: e.Confidence.Rank(),
			srcTop: e.SrcTopLevel, srcFile: sf, dstFile: df, srcDir: fileDir[sf], dstDir: fileDir[df], srcLine: srcLine,
			path: filepath.ToSlash(e.EvidenceFile), line: e.EvidenceLine}
		if d.path == "" {
			d.path, d.line = g.files[sf], srcLine
		}
		g.edges = append(g.edges, d)
	}
	return g
}

func floorOf(c string, def model.Confidence) model.Confidence {
	if c == "" {
		return def
	}
	return model.Confidence(c)
}

// floorRank is floorOf as a rank, for depEdge.atLeast.
func floorRank(c string, def model.Confidence) int { return floorOf(c, def).Rank() }

// maxForbidViolations bounds the violations one forbid_edge entry reports.
const maxForbidViolations = 200

// forbidEdges implements forbid_edge: one violation per forbidden dependency,
// at the file and line that write it, in the order they are written.
func forbidEdges(g *depGraph, rules []policy.ForbidEdge) ([]Violation, []string, error) {
	var out []Violation
	var notes []string
	for i, r := range rules {
		vs, note, err := forbidEdge(g, i, r)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, vs...)
		if note != "" {
			notes = append(notes, note)
		}
	}
	return out, notes, nil
}

// forbidEdge is the policy's i-th forbid_edge entry over g (i labels an entry
// with no name): at most maxForbidViolations violations, and a note when
// there were more.
func forbidEdge(g *depGraph, i int, r policy.ForbidEdge) ([]Violation, string, error) {
	id := policy.RuleID(policy.RuleForbidEdge)
	floor := floorRank(r.MinConfidence, model.ConfidenceMedium)
	kinds := map[model.EdgeKind]bool{}
	for _, k := range r.Kinds {
		kinds[model.EdgeKind(k)] = true
	}
	label := r.Name
	if label == "" {
		label = fmt.Sprintf("#%d (%s -> %s)", i+1, r.From, r.To)
	}
	// A glob is matched once per distinct file, not once per edge.
	from := newMemo(g.files, func(p string) bool { return arch.MatchPath(r.From, p) })
	to := newMemo(g.files, func(p string) bool { return arch.MatchPath(r.To, p) })
	except := newMemo(g.files, func(p string) bool { return r.ExceptFrom != "" && arch.MatchPath(r.ExceptFrom, p) })
	var hits []*depEdge
	for k := range g.edges {
		e := &g.edges[k]
		if (len(kinds) > 0 && !kinds[e.Kind]) || !e.atLeast(floor) ||
			e.srcFile == e.dstFile || !from.get(e.srcFile) || !to.get(e.dstFile) || except.get(e.srcFile) {
			continue
		}
		hits = append(hits, e)
	}
	sort.Slice(hits, func(a, b int) bool { return edgeBefore(hits[a], hits[b]) })
	n := len(hits)
	if err := g.needNames(hits[:min(n, maxForbidViolations)]); err != nil {
		return nil, "", fmt.Errorf("read names: %w", err)
	}
	var out []Violation
	for _, e := range hits[:min(n, maxForbidViolations)] {
		p, line := e.where()
		out = append(out, Violation{
			Rule: policy.RuleForbidEdge, RuleID: id, Severity: r.Severity.Or(),
			Message: fmt.Sprintf("forbid_edge %s: %s (%s) %s %s (%s)",
				label, g.srcNameOf(e), g.files[e.srcFile], e.Kind, g.dstNameOf(e), g.files[e.dstFile]),
			Path: p, Line: line, Confidence: string(e.Confidence),
			Evidence: []Evidence{{Path: p, Line: line, Detail: fmt.Sprintf("%s edge, %s", e.Kind, e.Confidence)}},
		})
	}
	note := ""
	if n > maxForbidViolations {
		note = fmt.Sprintf("forbid_edge %s: %d violations, the first %d listed", label, n, maxForbidViolations)
	}
	return out, note, nil
}

// maxPackageCycles bounds the cycles acyclic_packages reports.
const maxPackageCycles = 50

// pkgHop is the evidence chosen for one package-to-package dependency: the
// strongest edge, then the first written.
type pkgHop struct {
	path string
	line int
	conf model.Confidence
	rank int
}

// acyclicPackages implements acyclic_packages: Tarjan's strongly connected
// components over the package graph, and for each component of more than one
// package one violation naming a shortest cycle through its smallest package.
// Everything is sorted, so the same index always yields the same cycles in
// the same order with the same paths.
func acyclicPackages(ctx context.Context, g *depGraph, r policy.AcyclicPackages) ([]Violation, []string, error) {
	hops := packagePairs(g, r)
	pairs := make([]pair, 0, len(hops))
	for p := range hops {
		pairs = append(pairs, p)
	}
	return packageCycles(ctx, pairs, func([]pair) (map[pair]pkgHop, error) { return hops, nil }, r)
}

// packagePairs is g's package graph as acyclic_packages reads it: a pair for
// two packages (directories), both in scope, with a dependency between them
// at or above the floor that is not written in a Go test file, and for each
// the evidence chosen (see pkgHop).
func packagePairs(g *depGraph, r policy.AcyclicPackages) map[pair]pkgHop {
	floor := floorRank(r.MinConfidence, model.ConfidenceMedium)
	type dirPair struct{ from, to int }
	best := map[dirPair]pkgHop{}
	scoped := newMemo(g.dirs, func(d string) bool { return policy.InScope(r.Scope, d) })
	// A Go test file's imports are not part of its package's import graph:
	// go builds a package's tests as a separate unit, so a cycle closed only
	// by _test.go files (fs -> config -> context -> fs, through a test of fs)
	// is legal and builds. Counting them reported cycles no build has.
	goTest := newMemo(g.files, func(f string) bool { return strings.HasSuffix(f, "_test.go") })
	for k := range g.edges {
		e := &g.edges[k]
		if e.srcDir == e.dstDir || !e.atLeast(floor) || !scoped.get(e.srcDir) || !scoped.get(e.dstDir) || goTest.get(e.srcFile) {
			continue
		}
		h := pkgHop{e.path, e.line, e.Confidence, e.rank}
		key := dirPair{e.srcDir, e.dstDir}
		// The strongest edge, then the first written: chosen by value, so
		// the order the index returned the edges in does not matter.
		if cur, seen := best[key]; !seen || h.rank > cur.rank ||
			(h.rank == cur.rank && (h.path < cur.path || (h.path == cur.path && h.line < cur.line))) {
			best[key] = h
		}
	}
	hops := make(map[pair]pkgHop, len(best))
	for k, h := range best {
		hops[pair{g.dirs[k.from], g.dirs[k.to]}] = h
	}
	return hops
}

// packageCycles is acyclic_packages over a package graph given as its pairs.
// hopsOf returns the evidence of the pairs it is given, which are the hops
// of the cycles reported: the whole graph has it for every pair already, the
// summaries read it for those pairs only.
func packageCycles(ctx context.Context, pairs []pair, hopsOf func([]pair) (map[pair]pkgHop, error), r policy.AcyclicPackages) ([]Violation, []string, error) {
	nodeSet := map[string]bool{}
	adj := map[string][]string{}
	for _, p := range pairs {
		nodeSet[p.from], nodeSet[p.to] = true, true
		adj[p.from] = append(adj[p.from], p.to)
	}
	nodes := make([]string, 0, len(nodeSet))
	for n := range nodeSet {
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)
	for _, v := range adj {
		sort.Strings(v)
	}

	comps, err := tarjan(ctx, nodes, adj)
	if err != nil {
		return nil, nil, err
	}
	compOf := map[string]int{}
	for i, c := range comps {
		for _, n := range c {
			compOf[n] = i
		}
	}

	type cycle struct {
		loop []string
		size int
	}
	var found []cycle
	total := 0
	for _, c := range comps {
		if len(c) < 2 {
			continue
		}
		total++
		if len(found) >= maxPackageCycles {
			continue
		}
		found = append(found, cycle{shortestCycle(adj, compOf, c[0]), len(c)})
	}

	var out []Violation
	if len(found) > 0 {
		var need []pair
		for _, c := range found {
			for i := range c.loop {
				need = append(need, pair{c.loop[i], c.loop[(i+1)%len(c.loop)]})
			}
		}
		hops, err := hopsOf(need)
		if err != nil {
			return nil, nil, err
		}
		id := policy.RuleID(policy.RuleAcyclic)
		for _, c := range found {
			out = append(out, packageCycleViolation(r.Severity.Or(), id, c.loop, c.size, hops))
		}
	}
	var notes []string
	if total > len(out) {
		notes = append(notes, fmt.Sprintf("acyclic_packages: %d package cycles, the first %d listed", total, len(out)))
	}
	return out, notes, nil
}

// tarjan returns the strongly connected components of the graph, each sorted,
// in the order of their smallest node. Iterative, so a deep package graph
// cannot exhaust the stack.
func tarjan(ctx context.Context, nodes []string, adj map[string][]string) ([][]string, error) {
	index := map[string]int{}
	low := map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	var comps [][]string
	next := 0

	type frame struct {
		node string
		i    int // next neighbour to visit
	}
	for _, root := range nodes {
		if _, seen := index[root]; seen {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		work := []frame{{node: root}}
		index[root], low[root] = next, next
		next++
		stack = append(stack, root)
		onStack[root] = true
		for len(work) > 0 {
			f := &work[len(work)-1]
			if f.i < len(adj[f.node]) {
				m := adj[f.node][f.i]
				f.i++
				if _, seen := index[m]; !seen {
					index[m], low[m] = next, next
					next++
					stack = append(stack, m)
					onStack[m] = true
					work = append(work, frame{node: m})
				} else if onStack[m] && index[m] < low[f.node] {
					low[f.node] = index[m]
				}
				continue
			}
			n := f.node
			work = work[:len(work)-1]
			if len(work) > 0 {
				if p := work[len(work)-1].node; low[n] < low[p] {
					low[p] = low[n]
				}
			}
			if low[n] == index[n] {
				var comp []string
				for {
					top := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[top] = false
					comp = append(comp, top)
					if top == n {
						break
					}
				}
				sort.Strings(comp)
				comps = append(comps, comp)
			}
		}
	}
	sort.Slice(comps, func(i, j int) bool { return comps[i][0] < comps[j][0] })
	return comps, nil
}

// shortestCycle returns a shortest cycle through start inside its
// component, starting at start: the shortest path back from each of start's
// neighbours, the first neighbour in sorted order winning a tie.
func shortestCycle(adj map[string][]string, compOf map[string]int, start string) []string {
	var best []string
	for _, n := range adj[start] {
		if compOf[n] != compOf[start] {
			continue
		}
		back := shortestPath(adj, compOf, n, start)
		if back == nil {
			continue
		}
		loop := append([]string{start}, back[:len(back)-1]...)
		if best == nil || len(loop) < len(best) {
			best = loop
		}
	}
	return best
}

func packageCycleViolation(sev policy.Severity, id string, loop []string, size int, hops map[pair]pkgHop) Violation {
	v := Violation{Rule: policy.RuleAcyclic, RuleID: id, Severity: sev}
	weakest := model.ConfidenceExact
	for i := range loop {
		from, to := loop[i], loop[(i+1)%len(loop)]
		h := hops[pair{from, to}]
		if i == 0 {
			v.Path, v.Line = h.path, h.line
		}
		if h.conf.Rank() < weakest.Rank() {
			weakest = h.conf
		}
		v.Evidence = append(v.Evidence, Evidence{Path: h.path, Line: h.line,
			Detail: fmt.Sprintf("%s depends on %s (%s)", from, to, h.conf)})
	}
	v.Confidence = string(weakest)
	extra := ""
	if size > len(loop) {
		extra = fmt.Sprintf("; %d packages in all are in this cycle's strongly connected component", size)
	}
	v.Message = fmt.Sprintf("package cycle: %s -> %s%s", strings.Join(loop, " -> "), loop[0], extra)
	return v
}
