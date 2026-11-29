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
	// out holds the dependency edges from each file read so far.
	out map[int64][]registry.DependencyEdgeRef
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
	if len(srcFiles) == 0 || len(dstFiles) == 0 {
		return buildDepGraph(nil, s.paths, s.names), nil
	}
	if err := s.readOut(srcFiles); err != nil {
		return nil, err
	}
	into := make(map[int64]bool, len(dstFiles))
	for _, f := range dstFiles {
		into[f] = true
	}
	var refs []registry.DependencyEdgeRef
	for _, f := range srcFiles {
		for _, e := range s.out[f] {
			if into[e.DstFileID] {
				refs = append(refs, e)
			}
		}
	}
	return buildDepGraph(refs, s.paths, s.names), nil
}

// readOut reads the dependency edges from the given files' definitions that
// this evaluation has not read yet (dep_file_out), once for all the rules.
func (s *graphSource) readOut(files []int64) error {
	if s.out == nil {
		s.out = map[int64][]registry.DependencyEdgeRef{}
	}
	var need []int64
	for _, f := range files {
		if _, ok := s.out[f]; !ok {
			need = append(need, f)
			s.out[f] = nil // read below; a file with no row has no edge
		}
	}
	if len(need) == 0 {
		return nil
	}
	got, err := s.sum.OutEdges(s.ctx, need)
	if err != nil {
		return fmt.Errorf("read dependency edges: %w", err)
	}
	for f, refs := range got {
		s.out[f] = refs
	}
	return nil
}

// eachHopGraph reads the edges of the given pairs (nodes named as filesOf
// names them: directories or paths) with one read per source node: the edges
// from its files into the files of every target it is paired with. use is
// given each such graph and the pairs it holds. A hop is chosen from the
// edges of its own pair only, so the other targets' edges in the same graph
// change nothing.
func (s *graphSource) eachHopGraph(need []pair, filesOf map[string][]int64, use func(*depGraph, []pair) error) error {
	byFrom := map[string][]pair{}
	var froms []string
	for _, p := range need {
		if _, ok := byFrom[p.from]; !ok {
			froms = append(froms, p.from)
		}
		byFrom[p.from] = append(byFrom[p.from], p)
	}
	sort.Strings(froms)
	for _, from := range froms {
		want := byFrom[from]
		seen := map[string]bool{}
		var dst []int64
		for _, p := range want {
			if !seen[p.to] {
				seen[p.to] = true
				dst = append(dst, filesOf[p.to]...)
			}
		}
		g, err := s.subgraph(filesOf[from], dst)
		if err != nil {
			return err
		}
		if err := use(g, want); err != nil {
			return err
		}
	}
	return nil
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
// forbidEntry.
func (s *graphSource) forbidEdges(rules []policy.ForbidEdge) ([]Violation, []string, error) {
	if s.sum == nil {
		return forbidEdges(s.graph, rules)
	}
	var out []Violation
	var notes []string
	for i, r := range rules {
		vs, note, err := s.forbidEntry(i, r)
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

// forbidEntry is the i-th forbid_edge entry from the summaries: forbidEdge
// over the edges from the files its from glob matches into the files its to
// glob matches, which are every edge it can report or count.
func (s *graphSource) forbidEntry(i int, r policy.ForbidEdge) ([]Violation, string, error) {
	var from, to []int64
	for sp, ids := range s.pathFiles {
		if arch.MatchPath(r.From, sp) {
			from = append(from, ids...)
		}
		if arch.MatchPath(r.To, sp) {
			to = append(to, ids...)
		}
	}
	g, err := s.subgraph(from, to)
	if err != nil {
		return nil, "", err
	}
	return forbidEdge(g, i, r)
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
		err := s.eachHopGraph(need, s.dirFiles, func(g *depGraph, want []pair) error {
			found := packagePairs(g, r)
			for _, p := range want {
				h, ok := found[p]
				if !ok {
					return fmt.Errorf("the summaries hold %s -> %s but no edge of the index makes it; the index changed during the check", p.from, p.to)
				}
				hops[p] = h
			}
			return nil
		})
		return hops, err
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
		err := s.eachHopGraph(need, filesOf, func(g *depGraph, want []pair) error {
			found := cycleHops(g, level, changed)
			for _, p := range want {
				h, ok := found[p]
				if !ok {
					return fmt.Errorf("the summaries hold %s -> %s but no edge of the index makes it; the index changed during the check", p.from, p.to)
				}
				hops[p] = h
			}
			return nil
		})
		return hops, err
	}
	return cg, nil
}
