package check

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/metrics"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// maxCycleViolations bounds the cycles reported per run. One change that
// closes a loop through a hub can create hundreds of distinct cycles, all
// fixed by the same edit; listing them all buries the one edge to remove.
const maxCycleViolations = 20

// cycleFloor is the weakest edge confidence the cycle graph uses. A `low`
// edge is a name match that may not exist, and a cycle through one is a lead
// at best; failing a build on it would be failing on a guess.
const cycleFloor = model.ConfidenceMedium

// cycleKinds are the relationships that make one unit depend on another. The
// rest (CONTAINS, DOCUMENTS, EXPOSES, READS, WRITES, ...) either are not
// dependencies between code units or point at tables and config, and a
// "cycle" through them is not a build- or design-time dependency cycle.
var cycleKinds = map[model.EdgeKind]bool{
	model.EdgeImports: true, model.EdgeCalls: true, model.EdgeReferences: true,
	model.EdgeInstantiates: true, model.EdgeExtends: true, model.EdgeImplements: true,
}

// pair is one directed dependency between two graph nodes (files, or
// directories at package level).
type pair struct{ from, to string }

// hop is the best evidence for one pair: the lowest (file, line), so the
// choice does not depend on edge order.
type hop struct {
	path string
	line int
	// changed is true when this evidence line is in a changed file.
	changed bool
}

// cycles implements no_new_cycles.
//
// # What "new" can honestly mean here
//
// There is exactly one index run: the one built from the checked-out head.
// There is no base index to diff against, so "a cycle that is not present at
// base" cannot be computed, and claiming it would be the failure this
// project's whole design is arranged against. Instead the rule reports every
// cycle that contains at least one dependency whose evidence line is in a
// CHANGED file.
//
// That is a sound superset of "newly created": adding a cycle requires adding
// a dependency, and a new dependency is by construction written in a changed
// file, so no cycle the change creates is missed. It is not a subset: a cycle
// that already existed and runs through a line the change merely touched (or
// re-indexed) is reported too. The message says so every time, rather than
// calling anything new. Cycles that exist elsewhere in the repository and do
// not touch the change are not reported, which is what keeps the rule usable
// on a codebase that already has some.
//
// # Levels
//
// level: file makes each indexed file a node. level: package makes each
// directory a node, which is a Go package exactly and a reasonable proxy
// elsewhere. A dependency between two symbols is a dependency between their
// files (or directories); one inside a single node is ignored.
//
// A change that touches no indexed file cannot create a cycle, so the graph
// is not read at all then; otherwise it is read the way the other
// whole-graph rules read it, once per evaluation. Reading its own copy of
// every file, symbol and edge cost 4.7 s on a 17,700-file index, with the
// same cost for an empty diff.
func cycles(ctx context.Context, gs *graphSource, r policy.NoNewCycles, d impact.DiffReport) ([]Violation, []string, error) {
	level := r.Level
	if level == "" {
		level = policy.LevelPackage
	}
	changed := changedIndexFiles(d)
	if len(changed) == 0 {
		return nil, nil, nil
	}
	if err := gs.ready(); err != nil {
		return nil, nil, err
	}
	cg, err := gs.cycleGraphFor(level, changed)
	if err != nil {
		return nil, nil, err
	}
	return reportCycles(ctx, cg, r, level, d.IndexRootPrefix)
}

// changedIndexFiles is the diff's changed files, in index space.
func changedIndexFiles(d impact.DiffReport) map[string]bool {
	changed := map[string]bool{}
	for _, c := range d.ChangedFiles {
		if p, ok := indexSpace(d.IndexRootPrefix, c); ok {
			changed[p] = true
		}
	}
	return changed
}

// cycleNode is the node of the cycle graph a file is in: the file itself at
// level file, its directory at level package.
func cycleNode(level, file string) string {
	if level == policy.LevelFile {
		return file
	}
	return path.Dir(file)
}

// cycleHops is the evidence chosen for every pair of nodes g has a dependency
// between at or above cycleFloor. A dependency inside one node is ignored.
func cycleHops(g *depGraph, level string, changed map[string]bool) map[pair]hop {
	floor := cycleFloor.Rank()
	best := map[pair]hop{}
	for k := range g.edges {
		e := &g.edges[k]
		if !cycleKinds[e.Kind] || !e.atLeast(floor) {
			continue
		}
		from, to := cycleNode(level, g.files[e.srcFile]), cycleNode(level, g.files[e.dstFile])
		if from == to {
			continue
		}
		h := hop{path: e.path, line: e.line, changed: changed[e.path]}
		key := pair{from, to}
		cur, seen := best[key]
		// A changed-file line is preferred over an unchanged one for the same
		// pair, because that is the evidence this rule is about.
		if !seen || (h.changed && !cur.changed) ||
			(h.changed == cur.changed && (h.path < cur.path || (h.path == cur.path && h.line < cur.line))) {
			best[key] = h
		}
	}
	return best
}

// cycleGraph is the dependency graph as no_new_cycles needs it: every pair of
// nodes with a dependency at or above cycleFloor, the pairs with one written
// in a changed file, and the evidence of given pairs (hopsOf), which is asked
// only for the hops of the cycles reported.
type cycleGraph struct {
	pairs   []pair
	touched map[pair]bool
	hopsOf  func([]pair) (map[pair]hop, error)
}

// liveCycleGraph is the cycle graph of the whole dependency graph g.
func liveCycleGraph(g *depGraph, level string, changed map[string]bool) cycleGraph {
	best := cycleHops(g, level, changed)
	cg := cycleGraph{touched: map[pair]bool{}, hopsOf: func([]pair) (map[pair]hop, error) { return best, nil }}
	for k, h := range best {
		cg.pairs = append(cg.pairs, k)
		if h.changed {
			cg.touched[k] = true
		}
	}
	return cg
}

// reportCycles is no_new_cycles over a cycle graph: every cycle through a
// touched pair, at most maxCycleViolations of them, in a fixed order.
func reportCycles(ctx context.Context, cg cycleGraph, r policy.NoNewCycles, level, prefix string) ([]Violation, []string, error) {
	nodes := map[string]bool{}
	adj := map[string][]string{}
	es := make([]metrics.Edge, 0, len(cg.pairs))
	for _, k := range cg.pairs {
		nodes[k.from], nodes[k.to] = true, true
		es = append(es, metrics.Edge{From: k.from, To: k.to, Weight: 1})
		adj[k.from] = append(adj[k.from], k.to)
	}
	var ns []metrics.Node
	for n := range nodes {
		ns = append(ns, metrics.Node{Key: n, Kind: model.KindFile})
	}
	for _, v := range adj {
		sort.Strings(v)
	}
	mg := metrics.NewGraph(ns, es)
	comps, err := metrics.Components(ctx, mg)
	if err != nil {
		return nil, nil, err
	}
	compOf := map[string]int{}
	size := map[int]int{}
	for _, c := range comps {
		size[c.ID] = len(c.Members)
		for _, m := range c.Members {
			compOf[m] = c.ID
		}
	}

	// Walk the touched edges in a fixed order so the same index always
	// yields the same violations.
	var touched []pair
	for k := range cg.touched {
		if compOf[k.from] == compOf[k.to] && size[compOf[k.from]] > 1 {
			touched = append(touched, k)
		}
	}
	sort.Slice(touched, func(i, j int) bool {
		if touched[i].from != touched[j].from {
			return touched[i].from < touched[j].from
		}
		return touched[i].to < touched[j].to
	})

	seenCycle := map[string]bool{}
	var loops [][]string
	total := 0
	for _, e := range touched {
		cyc := shortestPath(adj, compOf, e.to, e.from)
		if cyc == nil {
			continue // not reachable back: cannot happen inside an SCC
		}
		// cyc runs e.to ... e.from, so the cycle is e.from followed by cyc
		// without its last node (which is e.from again).
		loop := append([]string{e.from}, cyc[:len(cyc)-1]...)
		key := canonical(loop)
		if seenCycle[key] {
			continue
		}
		seenCycle[key] = true
		total++
		if len(loops) >= maxCycleViolations {
			continue
		}
		loops = append(loops, loop)
	}

	var out []Violation
	if len(loops) > 0 {
		var need []pair
		for _, loop := range loops {
			for i := range loop {
				need = append(need, pair{loop[i], loop[(i+1)%len(loop)]})
			}
		}
		best, err := cg.hopsOf(need)
		if err != nil {
			return nil, nil, err
		}
		sev := r.Severity.Or()
		id := policy.RuleID(policy.RuleNoNewCycles)
		for _, loop := range loops {
			out = append(out, cycleViolation(sev, id, level, loop, best, prefix))
		}
	}

	var notes []string
	if total > len(out) {
		notes = append(notes, fmt.Sprintf("no_new_cycles: %d further cycle(s) through changed files were not listed; "+
			"the first %d are shown and breaking those dependencies usually clears the rest", total-len(out), len(out)))
	}
	return out, notes, nil
}

func cycleViolation(sev policy.Severity, id, level string, loop []string, best map[pair]hop, prefix string) Violation {
	var b strings.Builder
	for i, n := range loop {
		if i > 0 {
			b.WriteString(" -> ")
		}
		b.WriteString(n)
	}
	b.WriteString(" -> " + loop[0])

	v := Violation{Rule: policy.RuleNoNewCycles, RuleID: id, Severity: sev}
	for i := range loop {
		from, to := loop[i], loop[(i+1)%len(loop)]
		h := best[pair{from, to}]
		detail := fmt.Sprintf("%s depends on %s", from, to)
		if h.changed {
			detail += " (written in a changed file)"
			if v.Path == "" {
				v.Path, v.Line = repoPath(prefix, h.path), h.line
			}
		}
		v.Evidence = append(v.Evidence, Evidence{Path: repoPath(prefix, h.path), Line: h.line, Detail: detail})
	}
	v.Confidence = string(cycleFloor)
	v.Message = fmt.Sprintf("%s dependency cycle through the change: %s. It is reported because one of its dependencies is written in a changed file; "+
		"GraphLume has only the head index, so it cannot tell whether this cycle already existed before the change",
		level, b.String())
	return v
}

// shortestPath returns the shortest path from src to dst (inclusive of both)
// that stays inside src's component, or nil. Breadth-first over sorted
// neighbours, so the result is deterministic.
func shortestPath(adj map[string][]string, compOf map[string]int, src, dst string) []string {
	if src == dst {
		return []string{src}
	}
	prev := map[string]string{src: ""}
	queue := []string{src}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		for _, m := range adj[n] {
			if _, seen := prev[m]; seen || compOf[m] != compOf[src] {
				continue
			}
			prev[m] = n
			if m == dst {
				var p []string
				for x := m; x != ""; x = prev[x] {
					p = append([]string{x}, p...)
				}
				return p
			}
			queue = append(queue, m)
		}
	}
	return nil
}

// canonical names a cycle independently of where it starts, so the same loop
// found from two of its changed edges is reported once.
func canonical(loop []string) string {
	min := 0
	for i, n := range loop {
		if n < loop[min] {
			min = i
		}
	}
	rot := append(append([]string(nil), loop[min:]...), loop[:min]...)
	return strings.Join(rot, "\x00")
}
