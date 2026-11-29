package check

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"path/filepath"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/arch"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// dependencySummarySource is the registry's dependency summaries (schema v6):
// the graph summed to directory pairs and per-definition fan-out, read in one
// transaction (registry.DependencySummaries).
type dependencySummarySource interface {
	DependencySummaries(ctx context.Context, runID int64) (*registry.DependencySummaries, error)
}

// graphSource is how the whole-graph rules of one evaluation read the
// dependency graph. At the first rule that needs it, it chooses once: the
// summaries when the registry keeps them and they describe the run, read in
// one transaction held until Evaluate returns; otherwise every edge, read
// once (loadDepGraph). Each rule computes the same answer either way: the
// summaries say which pairs and definitions there are, and the edges of what
// a rule reports are read and chosen by the same functions the whole graph
// uses.
type graphSource struct {
	ctx   context.Context
	reg   Registry
	runID int64
	log   *slog.Logger

	decided bool
	sum     *registry.DependencySummaries // set: the rules read the summaries
	graph   *depGraph                     // set: the rules read every edge

	// With the summaries only, read once.
	paths        map[int64]string   // every file of the run, as stored
	dirFiles     map[string][]int64 // directory (slash) -> its files
	pathFiles    map[string][]int64 // slash path -> its files
	dirEdges     []registry.DirEdge
	haveDirEdges bool
}

func newGraphSource(ctx context.Context, reg Registry, runID int64, log *slog.Logger) *graphSource {
	if log == nil {
		log = slog.Default()
	}
	return &graphSource{ctx: ctx, reg: reg, runID: runID, log: log}
}

// ready makes the choice, once.
func (s *graphSource) ready() error {
	if s.decided {
		return nil
	}
	if src, ok := s.reg.(dependencySummarySource); ok {
		sum, err := src.DependencySummaries(s.ctx, s.runID)
		if err != nil {
			return fmt.Errorf("read dependency summaries: %w", err)
		}
		if sum.Fresh() {
			paths, err := sum.FilePaths(s.ctx)
			if err != nil {
				_ = sum.Close()
				return fmt.Errorf("read file paths: %w", err)
			}
			s.sum, s.decided = sum, true
			s.indexFiles(paths)
			s.log.Debug("policy: the whole-graph rules read the dependency summaries", "run", s.runID)
			return nil
		}
		if err := sum.Close(); err != nil {
			return fmt.Errorf("close dependency summaries: %w", err)
		}
		s.log.Debug("policy: the dependency summaries are being brought up to date; the whole-graph rules read every edge", "run", s.runID)
	}
	g, err := loadDepGraph(s.ctx, s.reg, s.runID)
	if err != nil {
		return err
	}
	s.graph, s.decided = g, true
	return nil
}

// close ends the summaries' transaction, if one is open.
func (s *graphSource) close() {
	if s.sum != nil {
		_ = s.sum.Close()
		s.sum = nil
	}
}

func (s *graphSource) indexFiles(paths map[int64]string) {
	s.paths = paths
	s.dirFiles = map[string][]int64{}
	s.pathFiles = map[string][]int64{}
	for id, p := range paths {
		sp := filepath.ToSlash(p)
		if sp == "" {
			continue
		}
		s.pathFiles[sp] = append(s.pathFiles[sp], id)
		d := path.Dir(sp)
		s.dirFiles[d] = append(s.dirFiles[d], id)
	}
}

func (s *graphSource) names(ids []int64) (map[int64]string, error) {
	return s.sum.SymbolNames(s.ctx, ids)
}

// subgraph is the dependency graph of the edges from srcFiles into dstFiles,
// built as the whole graph is, names read on demand.
func (s *graphSource) subgraph(srcFiles, dstFiles []int64) (*depGraph, error) {
	refs, err := s.sum.EdgesBetween(s.ctx, srcFiles, dstFiles, policy.DependencyKinds)
	if err != nil {
		return nil, fmt.Errorf("read dependency edges: %w", err)
	}
	return buildDepGraph(refs, s.paths, s.names), nil
}

func (s *graphSource) dirEdgeRows() ([]registry.DirEdge, error) {
	if !s.haveDirEdges {
		des, err := s.sum.DirEdges(s.ctx)
		if err != nil {
			return nil, fmt.Errorf("read directory dependencies: %w", err)
		}
		s.dirEdges, s.haveDirEdges = des, true
	}
	return s.dirEdges, nil
}

// maxOutDegree is max_out_degree. From the summaries: the definitions over
// the limit at the floor, filtered by scope on their file's path, named and
// placed as the whole graph names and places them.
func (s *graphSource) maxOutDegree(r policy.MaxOutDegree) ([]Violation, error) {
	if s.sum == nil {
		return maxOutDegree(s.graph, r)
	}
	floorConf := floorOf(r.MinConfidence, model.ConfidenceMedium)
	rows, err := s.sum.FanoutAbove(s.ctx, floorConf, r.Limit)
	if err != nil {
		return nil, fmt.Errorf("read fan-out: %w", err)
	}
	type over struct {
		file string
		line int
		top  bool
		id   int64
		n    int
	}
	var found []over
	var ids []int64
	for _, f := range rows {
		p := filepath.ToSlash(s.paths[f.FileID])
		if p == "" || !policy.InScope(r.Scope, p) {
			continue
		}
		line := f.SrcLine
		if f.SrcTopLevel {
			line = 0
		}
		found = append(found, over{p, line, f.SrcTopLevel, f.SrcID, f.N})
		if !f.SrcTopLevel {
			ids = append(ids, f.SrcID)
		}
	}
	names := map[int64]string{}
	if len(ids) > 0 {
		got, err := s.names(ids)
		if err != nil {
			return nil, fmt.Errorf("read names: %w", err)
		}
		for _, id := range ids {
			n, ok := got[id]
			if !ok {
				return nil, fmt.Errorf("read names: symbol %d is no longer in the index; it changed during the check", id)
			}
			names[id] = n
		}
	}
	id := policy.RuleID(policy.RuleMaxOutDegree)
	var vs []Violation
	for _, f := range found {
		name := f.file // a file's top-level code is named by its path
		if !f.top {
			name = names[f.id]
		}
		vs = append(vs, Violation{
			Rule: policy.RuleMaxOutDegree, RuleID: id, Severity: r.Severity.Or(),
			Confidence: string(floorConf), Path: f.file, Line: f.line,
			Message: fmt.Sprintf("%s has %d outgoing dependencies (limit %d)", name, f.n, r.Limit),
		})
	}
	sortOutDegree(vs)
	return vs, nil
}

// forbidEdges is forbid_edge. From the summaries, each entry is evaluated by
// forbidEdge over the part of the graph it can match (forbidCandidates).
func (s *graphSource) forbidEdges(rules []policy.ForbidEdge) ([]Violation, []string, error) {
	if s.sum == nil {
		return forbidEdges(s.graph, rules)
	}
	var out []Violation
	var notes []string
	for i, r := range rules {
		g, err := s.forbidCandidates(r)
		if err != nil {
			return nil, nil, err
		}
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

// forbidCandidates is the part of the graph a forbid_edge entry can match:
// the edges between the files that file_edges says have a dependency of the
// entry's kinds at or above its floor, from a file its from glob matches into
// one its to glob matches. forbidEdge filters them as it filters the whole
// graph, so it reports the same edges, in the same order, with the same
// count.
func (s *graphSource) forbidCandidates(r policy.ForbidEdge) (*depGraph, error) {
	kinds := policy.DependencyKinds
	if len(r.Kinds) > 0 {
		kinds = nil
		for _, k := range r.Kinds {
			if dependencyKinds[model.EdgeKind(k)] {
				kinds = append(kinds, k)
			}
		}
	}
	var from, to []int64
	for sp, ids := range s.pathFiles {
		if arch.MatchPath(r.From, sp) {
			from = append(from, ids...)
		}
		if arch.MatchPath(r.To, sp) {
			to = append(to, ids...)
		}
	}
	empty := &depGraph{lookup: s.names}
	if len(kinds) == 0 || len(from) == 0 || len(to) == 0 {
		return empty, nil
	}
	pairs, err := s.sum.FilePairs(s.ctx, kinds, floorOf(r.MinConfidence, model.ConfidenceMedium), from, to)
	if err != nil {
		return nil, fmt.Errorf("read file dependencies: %w", err)
	}
	if len(pairs) == 0 {
		return empty, nil
	}
	srcSet, dstSet := map[int64]bool{}, map[int64]bool{}
	for _, p := range pairs {
		srcSet[p.Src], dstSet[p.Dst] = true, true
	}
	return s.subgraph(sortedIDs(srcSet), sortedIDs(dstSet))
}

// acyclicPackages is acyclic_packages. From the summaries: the package graph
// is the directory pairs whose strongest non-test dependency reaches the
// floor, and the evidence of a reported hop is chosen by packagePairs from
// the edges between its two directories.
func (s *graphSource) acyclicPackages(r policy.AcyclicPackages) ([]Violation, []string, error) {
	if s.sum == nil {
		return acyclicPackages(s.ctx, s.graph, r)
	}
	des, err := s.dirEdgeRows()
	if err != nil {
		return nil, nil, err
	}
	floor := floorRank(r.MinConfidence, model.ConfidenceMedium)
	var pairs []pair
	for _, d := range des {
		if d.RankNonTest < floor || d.RankNonTest == 0 || !policy.InScope(r.Scope, d.Src) || !policy.InScope(r.Scope, d.Dst) {
			continue
		}
		pairs = append(pairs, pair{d.Src, d.Dst})
	}
	return packageCycles(s.ctx, pairs, func(need []pair) (map[pair]pkgHop, error) {
		hops := map[pair]pkgHop{}
		for _, p := range need {
			if _, done := hops[p]; done {
				continue
			}
			g, err := s.subgraph(s.dirFiles[p.from], s.dirFiles[p.to])
			if err != nil {
				return nil, err
			}
			h, ok := packagePairs(g, r)[p]
			if !ok {
				return nil, fmt.Errorf("the summaries hold %s -> %s but no edge of the index makes it; the index changed during the check", p.from, p.to)
			}
			hops[p] = h
		}
		return hops, nil
	}, r)
}

// cycleGraphFor is the cycle graph of no_new_cycles at the level. From the
// summaries: the pairs are the directory pairs at cycleFloor (level package)
// or the file pairs of file_edges (level file); the touched pairs come from
// the edges written in a changed file; the evidence of a reported hop is
// chosen by cycleHops from the edges between its two nodes.
func (s *graphSource) cycleGraphFor(level string, changed map[string]bool) (cycleGraph, error) {
	if s.sum == nil {
		return liveCycleGraph(s.graph, level, changed), nil
	}
	floor := cycleFloor.Rank()
	cg := cycleGraph{touched: map[pair]bool{}}
	filesOf := s.dirFiles
	if level == policy.LevelFile {
		filesOf = s.pathFiles
		fps, err := s.sum.FilePairs(s.ctx, policy.DependencyKinds, cycleFloor, nil, nil)
		if err != nil {
			return cg, fmt.Errorf("read file dependencies: %w", err)
		}
		seen := map[pair]bool{}
		for _, fp := range fps {
			a, b := filepath.ToSlash(s.paths[fp.Src]), filepath.ToSlash(s.paths[fp.Dst])
			k := pair{a, b}
			if a == "" || b == "" || a == b || seen[k] {
				continue
			}
			seen[k] = true
			cg.pairs = append(cg.pairs, k)
		}
	} else {
		des, err := s.dirEdgeRows()
		if err != nil {
			return cg, err
		}
		for _, d := range des {
			if d.RankAll >= floor {
				cg.pairs = append(cg.pairs, pair{d.Src, d.Dst})
			}
		}
	}

	var changedPaths []string
	var changedFiles []int64
	for p := range changed {
		changedPaths = append(changedPaths, p)
		changedFiles = append(changedFiles, s.pathFiles[p]...)
	}
	sort.Strings(changedPaths)
	refs, err := s.sum.EdgesWrittenIn(s.ctx, changedPaths, changedFiles, policy.DependencyKinds)
	if err != nil {
		return cg, fmt.Errorf("read dependencies written in changed files: %w", err)
	}
	written := buildDepGraph(refs, s.paths, nil)
	for k := range written.edges {
		e := &written.edges[k]
		if !cycleKinds[e.Kind] || !e.atLeast(floor) || !changed[e.path] {
			continue
		}
		from, to := cycleNode(level, written.files[e.srcFile]), cycleNode(level, written.files[e.dstFile])
		if from != to {
			cg.touched[pair{from, to}] = true
		}
	}

	cg.hopsOf = func(need []pair) (map[pair]hop, error) {
		hops := map[pair]hop{}
		for _, p := range need {
			if _, done := hops[p]; done {
				continue
			}
			g, err := s.subgraph(filesOf[p.from], filesOf[p.to])
			if err != nil {
				return nil, err
			}
			h, ok := cycleHops(g, level, changed)[p]
			if !ok {
				return nil, fmt.Errorf("the summaries hold %s -> %s but no edge of the index makes it; the index changed during the check", p.from, p.to)
			}
			hops[p] = h
		}
		return hops, nil
	}
	return cg, nil
}

func sortedIDs(set map[int64]bool) []int64 {
	out := make([]int64, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
