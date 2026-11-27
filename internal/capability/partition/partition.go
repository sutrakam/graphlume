// Package partition splits a set of symbols to change into groups that can be
// worked on apart, by separate agents or separate branches, and says how sure
// it is that the groups are apart.
//
// # What couples two targets
//
// Two targets go in one partition when any of these holds, directly or
// through a chain of other targets:
//
//   - they are defined in the same file, which two editors cannot both change
//     without a conflict;
//   - one calls the other through an exact or high CALLS edge;
//   - both WRITE the same table through an exact or high edge;
//   - both call, through an exact or high edge, one symbol that the change
//     set touches. A helper nobody is changing couples nothing; a helper being
//     changed under both of them does.
//
// Reading a table couples nothing, and neither does a medium or low edge.
//
// # Apart is not proven apart
//
// An empty relationship in this index means unresolved, not absent, so a
// partition is never called independent on the strength of what was not
// found. It is marked independence_unproven, with each reason, when one of
// its targets makes a call the index found candidates for and did not bind
// (or has not resolved yet), sits in a language whose binding rate is below
// capability.CoverageFloor, has more edges than the graph would return, or is
// linked to another partition by a medium or low edge; and when the change
// set could not be read, so a changed helper two partitions share is not
// ruled out. A single partition claims nothing and is never marked.
//
// # Deterministic
//
// Targets are deduplicated by symbol and ordered by file, line and qualified
// name; partitions are numbered in the order of their first member, and every
// list in the report is sorted. The same targets in any order give the same
// report.
package partition

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Reason names what couples two targets.
type Reason string

const (
	ReasonSameFile       Reason = "same_file"
	ReasonCalls          Reason = "calls"
	ReasonSameTableWrite Reason = "writes_same_table"
	ReasonSharedCallee   Reason = "shared_callee"
)

// Coupling is one reason two targets share a partition. A and B are the
// targets' qualified names; for ReasonCalls, A calls B.
type Coupling struct {
	Reason Reason `json:"reason"`
	A      string `json:"a"`
	B      string `json:"b"`

	// Via is the file, the table or the shared callee. Empty for a call.
	Via string `json:"via,omitempty"`

	// Confidence is the weakest edge the coupling rests on. Empty for the same
	// file, which is a fact about paths.
	Confidence model.Confidence `json:"confidence,omitempty"`
}

// Member is one target in a partition.
type Member struct {
	capability.Symbol
	Line     int    `json:"line"`
	Language string `json:"language,omitempty"`
}

// Partition is one group of targets to work on together.
type Partition struct {
	// ID numbers the partitions from 1 in report order.
	ID int `json:"id"`

	Members []Member `json:"members"`
	Files   []string `json:"files"`

	// Couplings are the reasons the members are together. Empty for a
	// partition of one.
	Couplings []Coupling `json:"couplings,omitempty"`

	// IndependenceUnproven says this partition cannot be shown to be apart
	// from the others; Reasons says why.
	IndependenceUnproven bool     `json:"independence_unproven"`
	Reasons              []string `json:"reasons,omitempty"`
}

// Report is one partitioning.
type Report struct {
	Partitions []Partition `json:"partitions"`

	// ChangedFiles is the change set the shared-callee rule was judged
	// against, sorted.
	ChangedFiles []string `json:"changed_files,omitempty"`

	Caveats []string `json:"caveats"`
}

// Caveat is carried by every report.
const Caveat = "Partitions are apart only as far as this index can see: a coupling through reflection, " +
	"dependency injection, a shared global, a message queue or a call the index did not record is not " +
	"represented. A partition not marked independence_unproven has none of the gaps listed here, which is " +
	"not proof that it has none at all."

// Options says what the change set is.
type Options struct {
	// Changed are the repository-relative files the change touches. A
	// definition in one of them is "in the diff" for the shared-callee rule.
	Changed []string

	// ChangedRead is true when Changed was read: an empty Changed is then an
	// empty change set, not an unknown one.
	ChangedRead bool

	// ChangedUnreadReason says why the change set could not be read.
	ChangedUnreadReason string
}

// UnboundCallReader is the optional half of capability.Registry that counts
// a definition's unbound calls (see registry.Registry.UnboundCallsWithin).
// Without it every target's calls are unknown, and every partition says so.
type UnboundCallReader interface {
	UnboundCallsWithin(ctx context.Context, runID int64, ids []int64) (map[int64]int, error)
}

// fileReader is the optional half of capability.Registry that reads a file's
// language, for a target resolved without it.
type fileReader interface {
	FileByPath(ctx context.Context, runID int64, path string) (*model.File, error)
}

var (
	_ UnboundCallReader = (*registry.Registry)(nil)
	_ fileReader        = (*registry.Registry)(nil)
)

// target is one member with the edges partitioning reads.
type target struct {
	Member
	calls  []graph.Neighbour
	writes []graph.Neighbour
	issues []string
}

// Analyze partitions targets.
func Analyze(ctx context.Context, deps capability.Deps, runID int64, targets []capability.Target, opts Options) (Report, error) {
	if err := deps.Validate(); err != nil {
		return Report{}, err
	}
	ts := dedupe(targets)
	if len(ts) == 0 {
		return Report{}, fmt.Errorf("partition: %w: no targets", capability.ErrTargetNotFound)
	}
	idx, err := deps.SymbolIndex(ctx, runID)
	if err != nil {
		return Report{}, err
	}
	if err := gather(ctx, deps, runID, ts); err != nil {
		return Report{}, err
	}

	pos := make(map[int64]int, len(ts))
	for i, t := range ts {
		pos[t.ID] = i
	}
	changed := changedDefinitions(idx, opts.Changed)

	uf := newUnionFind(len(ts))
	var couplings []Coupling
	var weak []weakLink
	couple := func(i, j int, c Coupling) {
		uf.union(i, j)
		couplings = append(couplings, c)
	}

	// Same file.
	byFile := map[string][]int{}
	for i, t := range ts {
		byFile[t.FilePath] = append(byFile[t.FilePath], i)
	}
	for _, f := range sortedKeys(byFile) {
		in := byFile[f]
		for _, j := range in[1:] {
			couple(in[0], j, Coupling{Reason: ReasonSameFile, A: ts[in[0]].FQN, B: ts[j].FQN, Via: f})
		}
	}

	// Direct calls between targets.
	for i, t := range ts {
		for _, n := range t.calls {
			j, ok := pos[n.SymbolID]
			if !ok || j == i {
				continue
			}
			if strong(n.Confidence) {
				couple(i, j, Coupling{Reason: ReasonCalls, A: t.FQN, B: ts[j].FQN, Confidence: n.Confidence})
			} else {
				weak = append(weak, weakLink{i: i, j: j, conf: n.Confidence,
					what: fmt.Sprintf("call links %s to %s", t.FQN, ts[j].FQN)})
			}
		}
	}

	// Writes to one table, and calls to one changed symbol.
	tables := sharedEnds(ts, func(t target) []graph.Neighbour { return t.writes }, nil)
	for _, e := range sortedEnds(tables) {
		if sym, ok := idx.Lookup(e.id); ok {
			e.label = sym.Name
		}
		link(e, ts, ReasonSameTableWrite, "write to table "+e.label, couple, &weak)
	}
	callees := sharedEnds(ts, func(t target) []graph.Neighbour { return t.calls }, func(id int64) bool {
		_, isTarget := pos[id]
		return !isTarget && changed[id]
	})
	for _, e := range sortedEnds(callees) {
		if sym, ok := idx.Lookup(e.id); ok {
			e.label = sym.FQN
		}
		link(e, ts, ReasonSharedCallee, "call to the changed "+e.label, couple, &weak)
	}

	rep := Report{ChangedFiles: sortedUnique(opts.Changed), Caveats: []string{Caveat}}
	if !opts.ChangedRead {
		rep.ChangedFiles = nil
	}
	rep.Partitions = assemble(ts, uf, couplings)

	if len(rep.Partitions) > 1 {
		partOf := make([]int, len(ts))
		for pi, p := range rep.Partitions {
			for _, m := range p.Members {
				partOf[pos[m.ID]] = pi
			}
		}
		reasons := make([][]string, len(rep.Partitions))
		for i, t := range ts {
			reasons[partOf[i]] = append(reasons[partOf[i]], t.issues...)
		}
		for _, w := range weak {
			pi, pj := partOf[w.i], partOf[w.j]
			if pi == pj {
				continue
			}
			r := fmt.Sprintf("a %s-confidence %s, which neither proves nor rules out a coupling", w.conf, w.what)
			reasons[pi] = append(reasons[pi], r)
			reasons[pj] = append(reasons[pj], r)
		}
		if !opts.ChangedRead {
			why := strings.TrimSuffix(opts.ChangedUnreadReason, ".")
			if why == "" {
				why = "no change set was given"
			}
			r := "the change set could not be read (" + why + "), so a changed symbol two partitions both call is not ruled out"
			for pi := range reasons {
				reasons[pi] = append(reasons[pi], r)
			}
		}
		for pi := range rep.Partitions {
			rep.Partitions[pi].Reasons = sortedUnique(reasons[pi])
			rep.Partitions[pi].IndependenceUnproven = len(rep.Partitions[pi].Reasons) > 0
		}
	}
	return rep, nil
}

// gather reads each target's outgoing edges, unbound calls and language
// coverage, and records what would leave its independence unproven.
func gather(ctx context.Context, deps capability.Deps, runID int64, ts []target) error {
	ids := make([]int64, len(ts))
	for i, t := range ts {
		ids[i] = t.ID
	}
	var unbound map[int64]int
	ur, canCount := deps.Registry.(UnboundCallReader)
	if canCount {
		var err error
		if unbound, err = ur.UnboundCallsWithin(ctx, runID, ids); err != nil {
			return fmt.Errorf("partition: %w", err)
		}
	}
	langs, err := deps.LanguageBindings(ctx, runID)
	if err != nil {
		return err
	}
	fr, canReadFiles := deps.Registry.(fileReader)

	for i := range ts {
		t := &ts[i]
		calls, callsCut, _, err := capability.NeighboursChecked(ctx, deps.Graph, t.ID, graph.Outgoing,
			[]model.EdgeKind{model.EdgeCalls}, model.ConfidenceLow)
		if err != nil {
			return fmt.Errorf("partition: calls of %s: %w", t.FQN, err)
		}
		writes, writesCut, _, err := capability.NeighboursChecked(ctx, deps.Graph, t.ID, graph.Outgoing,
			[]model.EdgeKind{model.EdgeWrites}, model.ConfidenceLow)
		if err != nil {
			return fmt.Errorf("partition: writes of %s: %w", t.FQN, err)
		}
		t.calls, t.writes = calls, writes
		if callsCut || writesCut {
			t.issues = append(t.issues, fmt.Sprintf("%s has more edges than the graph returns at once, so some "+
				"of its calls or writes were not read", t.FQN))
		}
		switch n := unbound[t.ID]; {
		case !canCount:
			t.issues = append(t.issues, fmt.Sprintf("whether %s makes calls the index did not bind could not be read", t.FQN))
		case n > 0:
			t.issues = append(t.issues, fmt.Sprintf("%s makes %d outgoing call(s) the index found candidates for and "+
				"did not bind, or has not resolved yet; one of them may reach another partition", t.FQN, n))
		}

		if t.Language == "" && canReadFiles {
			if f, err := fr.FileByPath(ctx, runID, t.FilePath); err == nil {
				t.Language = f.Language
			}
		}
		if issue := coverageIssue(langs, t.Member); issue != "" {
			t.issues = append(t.issues, issue)
		}
	}
	return nil
}

// coverageIssue says why the binding of t's language cannot support a claim
// that nothing calls across partitions, or "" when it can.
func coverageIssue(langs map[string]registry.LanguageBinding, m Member) string {
	if langs == nil {
		return fmt.Sprintf("the binding coverage for %s could not be read", m.FilePath)
	}
	if m.Language == "" {
		return fmt.Sprintf("%s has no language in the index, so its binding coverage is unknown", m.FilePath)
	}
	lb := capability.LanguageBindingFor(langs, m.Language)
	lang := capability.DisplayLanguage(m.Language)
	switch {
	case lb.Files == 0:
		return fmt.Sprintf("the index holds no %s file, so the binding coverage for %s is unknown", lang, m.FilePath)
	case !lb.ExtractsReferences():
		return fmt.Sprintf("GraphLume records no references for %s, so no call out of %s can be seen", lang, m.FilePath)
	case lb.Bindable() > 0 && lb.BindingRate() < capability.CoverageFloor:
		return fmt.Sprintf("%s is %s, where %.0f%% of the %d bindable references are bound: below the coverage "+
			"floor of %.0f%%", m.FilePath, lang, 100*lb.BindingRate(), lb.Bindable(), 100*capability.CoverageFloor)
	}
	return ""
}

// weakLink is a medium or low edge between two targets: not a coupling, and
// not an absence of one.
type weakLink struct {
	i, j int
	conf model.Confidence
	what string
}

// end is a symbol several targets reach by one kind of edge.
type end struct {
	id    int64
	label string
	// from are the targets reaching it, in target order, with the edge each
	// reaches it by.
	from []reach
}

type reach struct {
	i    int
	conf model.Confidence
}

// sharedEnds collects the symbols two or more targets reach through edges.
// keep, when set, limits which symbols count.
func sharedEnds(ts []target, edges func(target) []graph.Neighbour, keep func(int64) bool) map[int64]*end {
	ends := map[int64]*end{}
	for i, t := range ts {
		best := map[int64]model.Confidence{}
		for _, n := range edges(t) {
			if keep != nil && !keep(n.SymbolID) {
				continue
			}
			if c, seen := best[n.SymbolID]; !seen || n.Confidence.Rank() > c.Rank() {
				best[n.SymbolID] = n.Confidence
			}
		}
		for id, conf := range best {
			e := ends[id]
			if e == nil {
				e = &end{id: id, label: fmt.Sprint(id)}
				ends[id] = e
			}
			e.from = append(e.from, reach{i: i, conf: conf})
		}
	}
	for id, e := range ends {
		if len(e.from) < 2 {
			delete(ends, id)
			continue
		}
		sort.Slice(e.from, func(a, b int) bool { return e.from[a].i < e.from[b].i })
	}
	return ends
}

func sortedEnds(m map[int64]*end) []*end {
	out := make([]*end, 0, len(m))
	for _, e := range m {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// link couples the targets that reach e strongly, and records a weak link
// between every target that reaches it weakly and the others.
func link(e *end, ts []target, reason Reason, what string, couple func(i, j int, c Coupling), weak *[]weakLink) {
	var strongFrom, weakFrom []reach
	for _, r := range e.from {
		if strong(r.conf) {
			strongFrom = append(strongFrom, r)
		} else {
			weakFrom = append(weakFrom, r)
		}
	}
	for k := 1; k < len(strongFrom); k++ {
		a, b := strongFrom[0], strongFrom[k]
		couple(a.i, b.i, Coupling{Reason: reason, A: ts[a.i].FQN, B: ts[b.i].FQN, Via: e.label,
			Confidence: weaker(a.conf, b.conf)})
	}
	for _, w := range weakFrom {
		for _, o := range e.from {
			if o.i == w.i {
				continue
			}
			*weak = append(*weak, weakLink{i: w.i, j: o.i, conf: weaker(w.conf, o.conf),
				what: fmt.Sprintf("%s from %s and %s", what, ts[w.i].FQN, ts[o.i].FQN)})
		}
	}
}

// assemble groups the targets by their union-find root, in target order.
func assemble(ts []target, uf *unionFind, couplings []Coupling) []Partition {
	byRoot := map[int]int{}
	var parts []Partition
	partOf := make([]int, len(ts))
	for i, t := range ts {
		r := uf.find(i)
		pi, ok := byRoot[r]
		if !ok {
			pi = len(parts)
			byRoot[r] = pi
			parts = append(parts, Partition{ID: pi + 1})
		}
		partOf[i] = pi
		parts[pi].Members = append(parts[pi].Members, t.Member)
	}
	fqnPart := map[string]int{}
	for i, t := range ts {
		fqnPart[t.FQN] = partOf[i]
	}
	for _, c := range couplings {
		pi := fqnPart[c.A]
		parts[pi].Couplings = append(parts[pi].Couplings, c)
	}
	for pi := range parts {
		p := &parts[pi]
		files := map[string]bool{}
		for _, m := range p.Members {
			files[m.FilePath] = true
		}
		p.Files = sortedKeys(files)
		sort.Slice(p.Couplings, func(i, j int) bool {
			a, b := p.Couplings[i], p.Couplings[j]
			if a.Reason != b.Reason {
				return a.Reason < b.Reason
			}
			if a.A != b.A {
				return a.A < b.A
			}
			if a.B != b.B {
				return a.B < b.B
			}
			return a.Via < b.Via
		})
	}
	return parts
}

// dedupe keeps one target per symbol, ordered by file, line and qualified
// name.
func dedupe(in []capability.Target) []target {
	seen := map[int64]bool{}
	var out []target
	for _, t := range in {
		if t.SymbolID == 0 || seen[t.SymbolID] {
			continue
		}
		seen[t.SymbolID] = true
		out = append(out, target{Member: Member{
			Symbol: capability.Symbol{ID: t.SymbolID, Name: t.Name, FQN: t.FQN, Kind: t.Kind,
				FilePath: t.FilePath, Exported: t.Exported},
			Line: t.Line, Language: t.Language,
		}})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.FilePath != b.FilePath {
			return a.FilePath < b.FilePath
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.FQN != b.FQN {
			return a.FQN < b.FQN
		}
		return a.ID < b.ID
	})
	return out
}

// changedDefinitions are the definitions in the changed files.
func changedDefinitions(idx *capability.SymbolIndex, changed []string) map[int64]bool {
	out := map[int64]bool{}
	for _, f := range changed {
		for _, s := range idx.InDir(path.Dir(f)) {
			if s.FilePath == f {
				out[s.ID] = true
			}
		}
	}
	return out
}

func strong(c model.Confidence) bool { return c.AtLeast(model.ConfidenceHigh) }

func weaker(a, b model.Confidence) model.Confidence {
	if b.Rank() < a.Rank() {
		return b
	}
	return a
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedUnique(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	set := make(map[string]bool, len(in))
	for _, s := range in {
		set[s] = true
	}
	return sortedKeys(set)
}

// unionFind is a disjoint-set forest over target indices. The smaller index
// is always the root, so the forest's shape, and everything read from it,
// does not depend on the order the unions arrive in.
type unionFind struct{ parent []int }

func newUnionFind(n int) *unionFind {
	p := make([]int, n)
	for i := range p {
		p[i] = i
	}
	return &unionFind{parent: p}
}

func (u *unionFind) find(i int) int {
	for u.parent[i] != i {
		u.parent[i] = u.parent[u.parent[i]]
		i = u.parent[i]
	}
	return i
}

func (u *unionFind) union(i, j int) {
	ri, rj := u.find(i), u.find(j)
	switch {
	case ri < rj:
		u.parent[rj] = ri
	case rj < ri:
		u.parent[ri] = rj
	}
}
