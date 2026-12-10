// Package taint finds call paths from an entry point to a dangerous call.
//
// WHAT A FINDING MEANS. A finding is a chain of CALLS edges from an entry
// point (a handler a route is bound to, or a ServeHTTP method) to a call
// named like a sink (exec.Command, cursor.execute), with no definition named
// like a sanitizer in between. It is a call path, not a data flow: nothing
// here proves that the request's input is what reaches the sink. Read it as
// a lead to inspect.
//
// WHAT IT NEVER CLAIMS. Confidence starts at high and only falls: it is the
// weakest edge on the path, and a sink matched on the text of a call site
// (the receiver and name as written) is medium at most. Only a compiler may
// claim exact, and no compiler checked a taint path, so nothing here is ever
// exact.
//
// WHAT IT CANNOT SEE is reported as a blindspot, never as a clean result:
// calls the index could not bind (into libraries, through interfaces, by
// reflection or eval) are not followed, budgets that ran out are named, and
// a repository with no route-bound handler has no entry points to start
// from. An empty result means no path was found, not that none exists.
//
// WHAT IT READS. Only what the walked entry points reach, a frontier at a
// time through Graph, never the whole run. Scoped to changed files, it walks
// only the entry points that reach a definition in one (see Walk), which is
// what makes a call after an edit cheap: on a 17,700-file repository the
// whole-run read alone was 3-6 s and 700 MB.
package taint

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Rule is one class of dangerous call.
type Rule struct {
	ID       string `json:"id"`
	Severity string `json:"severity"` // "critical" | "high" | "medium"
	// Sinks are fully qualified call names: "exec.Command" — the package or
	// receiver and the function as written at the call site — or, for a
	// definition in this repository, "Type.Method" or "pkg.Func" (pkg is the
	// directory the definition's file is in). A bare name is never a sink.
	Sinks []string `json:"sinks"`
	// Sanitizers are word prefixes of definition names ("sanitize" matches
	// SanitizeInput and sanitize_path). A path through one is cut.
	Sanitizers []string `json:"sanitizers"`
}

// DefaultRules returns the built-in rules.
//
// The SQL sinks name the handle as code usually calls it (db.Exec,
// cursor.execute): without type information a handle named otherwise is
// missed, which the report says.
func DefaultRules() []Rule {
	return []Rule{
		{
			ID:       "cmd-injection",
			Severity: "critical",
			Sinks: []string{
				"exec.Command", "exec.CommandContext", "os.StartProcess", "syscall.Exec",
				"subprocess.run", "subprocess.Popen", "subprocess.call", "subprocess.check_call", "subprocess.check_output",
				"os.system", "os.popen",
				"child_process.exec", "child_process.execSync", "child_process.spawn",
			},
			Sanitizers: []string{"sanitize", "validate", "allowlist", "escape", "quote"},
		},
		{
			ID:       "sql-injection",
			Severity: "critical",
			Sinks: []string{
				"db.Exec", "db.ExecContext", "db.Query", "db.QueryContext", "db.QueryRow", "db.QueryRowContext",
				"tx.Exec", "tx.ExecContext", "tx.Query", "tx.QueryContext",
				"cursor.execute", "cursor.executemany", "conn.execute", "connection.execute", "session.execute",
				"sequelize.query", "knex.raw",
			},
			Sanitizers: []string{"sanitize", "escape", "validate", "quote"},
		},
	}
}

// CallSite is one call the parser saw, as written: the name called and the
// receiver or package it was called on.
type CallSite struct {
	File     string
	Line     int
	Name     string
	Receiver string
}

// SinkNames returns the call names the rules' sinks end in, plus the
// dynamic-dispatch calls reported as blindspots: the names whose call sites
// Analyze needs.
func SinkNames(rules []Rule) []string {
	seen := map[string]bool{}
	for _, r := range rules {
		for _, s := range r.Sinks {
			if i := strings.LastIndexByte(s, '.'); i > 0 {
				seen[s[i+1:]] = true
			}
		}
	}
	for n := range dynamicCalls {
		seen[n] = true
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// dynamicCalls are calls whose target is chosen at run time. A path through
// one cannot be followed; each is reported as a blindspot. bare means the
// name counts only when called with no receiver (Python's eval, not re.exec).
var dynamicCalls = map[string]struct{ bare bool }{
	"MethodByName":  {},
	"import_module": {},
	"invoke":        {},
	"getattr":       {bare: true},
	"eval":          {bare: true},
	"exec":          {bare: true},
	"__import__":    {bare: true},
}

// FlowStep is one hop along a path.
type FlowStep struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Symbol string `json:"symbol"`
	Kind   string `json:"kind"` // "source" | "propagate" | "sink"
}

// Finding is a path from an entry point to a sink with no sanitizer on it.
type Finding struct {
	RuleID     string     `json:"rule_id"`
	Severity   string     `json:"severity"`
	Confidence string     `json:"confidence"` // high, medium or low; never exact
	Path       []FlowStep `json:"path"`
	Summary    string     `json:"summary"`
}

// Options bounds the walk.
type Options struct {
	// MaxCallDepth is the most CALLS hops from an entry point. Default 8.
	MaxCallDepth int
	// MaxStatesPerSource is each entry point's own budget of definitions
	// visited, so one large handler cannot starve the others. Default 2000.
	MaxStatesPerSource int
	// MaxSources caps the entry points walked. Default 1000.
	MaxSources int
	// OnLevel, when set, is called after each level of the reads Walk makes
	// (the callers of a changed file, then the calls from the entry points)
	// with the level just finished and the definitions held so far.
	OnLevel func(level, nodes int)
}

// Report is the findings and what the analysis could not see.
type Report struct {
	// Scope is "full" when every entry point was a candidate, "diff" when
	// only those that reach a changed file were.
	Scope string `json:"scope"`
	// Changed is the changed files a diff-scoped walk started from.
	Changed       []string  `json:"changed,omitempty"`
	Findings      []Finding `json:"findings"`
	Blindspots    []string  `json:"blindspots"`
	Sources       int       `json:"sources"`
	VisitedStates int       `json:"visited_states"`
}

// maxListed caps how many blindspots of one kind are listed individually.
const maxListed = 5

var confRank = map[model.Confidence]int{
	model.ConfidenceLow:    0,
	model.ConfidenceMedium: 1,
	model.ConfidenceHigh:   2,
	model.ConfidenceExact:  3,
}

// weaker returns the weaker of two confidences; an unknown one is low.
func weaker(a, b model.Confidence) model.Confidence {
	ra, oka := confRank[a]
	rb, okb := confRank[b]
	if !oka || !okb {
		return model.ConfidenceLow
	}
	if ra <= rb {
		return a
	}
	return b
}

// Ceiling is the strongest confidence a finding may carry: a call path is an
// inference, and only a compiler may claim exact.
const Ceiling = model.ConfidenceHigh

// qualifiedForms are the names a definition answers to as a sink: the part
// of its FQN after the file ("DB.ExecSQL") and that prefixed with its
// package directory ("store.DB.ExecSQL").
func qualifiedForms(s model.Symbol, file string) []string {
	q := s.FQN
	if i := strings.LastIndexByte(q, ':'); i >= 0 {
		q = q[i+1:]
	}
	if q == "" {
		q = s.Name
	}
	forms := []string{q}
	if dir := path.Base(path.Dir(file)); dir != "." && dir != "/" && dir != "" {
		forms = append(forms, dir+"."+q)
	}
	return forms
}

func sanitizerNamed(name string, prefixes []string) bool {
	low := strings.ToLower(name)
	for _, p := range prefixes {
		if strings.HasPrefix(low, strings.ToLower(p)) {
			return true
		}
	}
	return false
}

func callable(k model.EntityKind) bool {
	switch k {
	case model.KindFunction, model.KindMethod:
		return true
	}
	return false
}

// siteHit is a call site inside a definition: a sink or a dynamic call.
type siteHit struct {
	site CallSite
	sink string // the qualified sink it matches; "" for a dynamic call
}

// Walk finds call paths from entry points to sinks, each entry point with
// its own budget. With scope.Changed empty it starts from every entry point
// in the index; otherwise only from those that reach a definition in a
// changed file (see affectedEntries). Either way it reads only the part of
// the graph its entry points reach (see load), and a scoped walk of an entry
// point is the same walk a whole-index one makes of it.
func Walk(ctx context.Context, g Graph, rules []Rule, opts Options, scope Scope) (Report, error) {
	if opts.MaxCallDepth <= 0 {
		opts.MaxCallDepth = 8
	}
	if opts.MaxStatesPerSource <= 0 {
		opts.MaxStatesPerSource = 2000
	}
	if opts.MaxSources <= 0 {
		opts.MaxSources = 1000
	}
	if len(rules) == 0 {
		rules = DefaultRules()
	}

	rep := Report{Scope: "full"}
	rep.Blindspots = []string{
		"Only calls the index bound to a definition are followed. Calls into libraries, through " +
			"interfaces without a compiler index, and by reflection or eval are not, so an empty " +
			"result means no path was found, not that none exists.",
		"A finding is a call path, not a data flow: it does not prove the input reaches the sink.",
	}
	var sources []int64
	whole := len(scope.Changed) == 0
	if !whole {
		changed := sortedUnique(scope.Changed)
		aff, err := affectedEntries(ctx, g, changed, opts.MaxCallDepth, opts.OnLevel)
		if err != nil {
			return Report{}, err
		}
		if aff.overflow {
			whole = true
			rep.Blindspots = append(rep.Blindspots, fmt.Sprintf("The %d changed file(s) are reached through "+
				"more than %d definitions' callers, so every entry point was walked instead of only those "+
				"that reach the change.", len(changed), maxAffected))
		} else {
			rep.Scope, rep.Changed, sources = "diff", changed, aff.entries
			rep.Blindspots = append(rep.Blindspots, fmt.Sprintf("Diff-scoped: only the %d entry point(s) "+
				"that reach a definition in the %d changed file(s) within %d bound calls were walked; "+
				"an entry point that reaches the change only through calls the index could not bind "+
				"was not.", len(aff.entries), len(changed), opts.MaxCallDepth))
			if n := len(aff.unindexed); n > 0 {
				listed := aff.unindexed[:min(n, maxListed)]
				rep.Blindspots = append(rep.Blindspots, fmt.Sprintf("%d changed file(s) hold no definition "+
					"in the index (deleted, not yet indexed, or not source): %s.", n, strings.Join(listed, ", ")))
			}
		}
	}
	if whole {
		var err error
		if sources, err = entryPoints(ctx, g); err != nil {
			return Report{}, err
		}
	}
	if len(sources) == 0 {
		if rep.Scope == "diff" {
			rep.Blindspots = append(rep.Blindspots, "No entry point reaches a definition in the changed "+
				"files over calls the index bound, so nothing was walked. This is unresolved, not clean.")
		} else {
			rep.Blindspots = append(rep.Blindspots, "No entry points: no route in this index is bound to a "+
				"handler and no ServeHTTP method is indexed, so nothing was walked. This is unresolved, not clean.")
		}
		return rep, nil
	}
	if len(sources) > opts.MaxSources {
		rep.Blindspots = append(rep.Blindspots, fmt.Sprintf("%d entry points; walked the first %d (max_sources). "+
			"The rest are unverified.", len(sources), opts.MaxSources))
		sources = sources[:opts.MaxSources]
	}
	rep.Sources = len(sources)

	sg, err := load(ctx, g, sources, opts.MaxCallDepth, SinkNames(rules), opts.OnLevel)
	if err != nil {
		return Report{}, err
	}
	walk(ctx, sg, rules, opts, &rep)
	return rep, nil
}

// pathStep is one step of a walk, stored once in the walk's arena; parent is
// the index of the step before it, -1 for the source. A queued definition
// carries its step's index instead of a copy of its path, so the walk's
// memory grows with the definitions it reaches, not with their depth, and a
// path is rebuilt only when a finding needs it.
type pathStep struct {
	step   FlowStep
	parent int
}

// walk walks sg from each of its sources, for each rule.
func walk(ctx context.Context, sg subgraph, rules []Rule, opts Options, rep *Report) {
	// Sink definitions and sink call sites, per rule.
	type ruleIndex struct {
		rule     Rule
		sinkSyms map[int64]string // symbol -> the sink it answers to
		sinks    map[string]bool
	}
	idx := make([]ruleIndex, 0, len(rules))
	for _, r := range rules {
		ri := ruleIndex{rule: r, sinkSyms: map[int64]string{}, sinks: map[string]bool{}}
		for _, s := range r.Sinks {
			if strings.Contains(s, ".") {
				ri.sinks[s] = true
			}
		}
		for _, d := range sg.syms {
			if !callable(d.Kind) {
				continue
			}
			for _, f := range qualifiedForms(d.Symbol, d.File) {
				if ri.sinks[f] {
					ri.sinkSyms[d.ID] = f
					break
				}
			}
		}
		idx = append(idx, ri)
	}
	allSinks := map[string]bool{}
	for _, ri := range idx {
		for s := range ri.sinks {
			allSinks[s] = true
		}
	}
	sitesIn := map[int64][]siteHit{}
	for _, cs := range sg.sites {
		var hit siteHit
		q := cs.Name
		if cs.Receiver != "" {
			q = cs.Receiver + "." + cs.Name
		}
		switch d, dyn := dynamicCalls[cs.Name]; {
		case allSinks[q]:
			hit = siteHit{site: cs, sink: q}
		case dyn && (!d.bare || cs.Receiver == ""):
			hit = siteHit{site: cs}
		default:
			continue
		}
		if owner, ok := enclosing(sg.byFile[cs.File], cs.Line); ok {
			sitesIn[owner] = append(sitesIn[owner], hit)
		}
	}

	var (
		budgetHits, depthHits, dynamicHits int
		dynamicSeen                        = map[string]bool{}
		findingSeen                        = map[string]bool{}
	)
	stepFor := func(d Definition, kind string) FlowStep {
		return FlowStep{File: d.File, Line: d.Range.Start.Line, Symbol: d.Name, Kind: kind}
	}
	type item struct {
		id    int64
		at    int // the step that reached id, in steps
		depth int // calls from the source
		conf  model.Confidence
	}
	var steps []pathStep
	// pathTo is the path from the source to the step at, then last when it
	// is not nil.
	pathTo := func(at int, last *FlowStep) []FlowStep {
		n := 0
		for i := at; i >= 0; i = steps[i].parent {
			n++
		}
		if last != nil {
			n++
		}
		p := make([]FlowStep, n)
		k := n - 1
		if last != nil {
			p[k] = *last
			k--
		}
		for i := at; i >= 0; i = steps[i].parent {
			p[k] = steps[i].step
			k--
		}
		return p
	}

	// One queue, one step arena and one visited set serve every walk, emptied
	// between them. The queue is read by index rather than sliced from the
	// front, so its backing array survives for the next walk.
	var queue []item
	visited := map[int64]bool{}
	for _, srcID := range sg.sources {
		if ctx.Err() != nil {
			rep.Blindspots = append(rep.Blindspots, "Cancelled before every entry point was walked; the rest are unverified.")
			break
		}
		src := sg.syms[srcID]
		for _, ri := range idx {
			if sanitizerNamed(src.Name, ri.rule.Sanitizers) {
				continue
			}
			addFinding := func(p []FlowStep, conf model.Confidence, sink string) {
				conf = weaker(conf, Ceiling)
				key := ri.rule.ID + "|" + fmt.Sprint(srcID) + "|" + sink + "|" + p[len(p)-1].File + fmt.Sprint(p[len(p)-1].Line)
				if findingSeen[key] {
					return
				}
				findingSeen[key] = true
				rep.Findings = append(rep.Findings, Finding{
					RuleID:     ri.rule.ID,
					Severity:   ri.rule.Severity,
					Confidence: string(conf),
					Path:       p,
					Summary: fmt.Sprintf("%s: call path from %s to %s with no sanitizer on it",
						ri.rule.ID, src.Name, sink),
				})
			}

			clear(visited)
			visited[srcID] = true
			steps = append(steps[:0], pathStep{step: stepFor(src, "source"), parent: -1})
			queue = append(queue[:0], item{id: srcID, at: 0, depth: 0, conf: Ceiling})
			states := 0
			for head := 0; head < len(queue); head++ {
				if states >= opts.MaxStatesPerSource {
					budgetHits++
					if budgetHits <= maxListed {
						rep.Blindspots = append(rep.Blindspots, fmt.Sprintf("%s from %s: stopped after %d definitions "+
							"(max_states_per_source); paths beyond are unverified.", ri.rule.ID, src.Name, states))
					}
					break
				}
				cur := queue[head]
				states++
				rep.VisitedStates++

				// Calls made in this definition's own body.
				for _, h := range sitesIn[cur.id] {
					if h.sink == "" {
						k := h.site.File + fmt.Sprint(h.site.Line)
						if !dynamicSeen[k] {
							dynamicSeen[k] = true
							dynamicHits++
							if dynamicHits <= maxListed {
								rep.Blindspots = append(rep.Blindspots, fmt.Sprintf("Dynamic call %s at %s:%d: "+
									"calls through it are not followed.", h.site.Name, h.site.File, h.site.Line))
							}
						}
						continue
					}
					if !ri.sinks[h.sink] {
						continue
					}
					last := FlowStep{File: h.site.File, Line: h.site.Line, Symbol: h.sink, Kind: "sink"}
					// Matched on the call's text, not on a binding.
					addFinding(pathTo(cur.at, &last), weaker(cur.conf, model.ConfidenceMedium), h.sink)
				}

				if cur.depth >= opts.MaxCallDepth {
					if len(sg.adj[cur.id]) > 0 {
						depthHits++
						if depthHits <= maxListed {
							rep.Blindspots = append(rep.Blindspots, fmt.Sprintf("%s from %s: depth %d reached at %s; "+
								"calls beyond are unverified.", ri.rule.ID, src.Name, opts.MaxCallDepth, steps[cur.at].step.Symbol))
						}
					}
					continue
				}
				for _, e := range sg.adj[cur.id] {
					dst, ok := sg.syms[e.DstID]
					if !ok || visited[dst.ID] {
						continue
					}
					visited[dst.ID] = true
					if sanitizerNamed(dst.Name, ri.rule.Sanitizers) {
						continue
					}
					conf := weaker(cur.conf, e.Confidence)
					if sink, ok := ri.sinkSyms[dst.ID]; ok {
						last := stepFor(dst, "sink")
						addFinding(pathTo(cur.at, &last), conf, sink)
						continue
					}
					steps = append(steps, pathStep{step: stepFor(dst, "propagate"), parent: cur.at})
					queue = append(queue, item{id: dst.ID, at: len(steps) - 1, depth: cur.depth + 1, conf: conf})
				}
			}
		}
	}
	if budgetHits > maxListed {
		rep.Blindspots = append(rep.Blindspots, fmt.Sprintf("%d walks in all ran out of budget (first %d listed).", budgetHits, maxListed))
	}
	if depthHits > maxListed {
		rep.Blindspots = append(rep.Blindspots, fmt.Sprintf("%d paths in all reached the depth cap (first %d listed).", depthHits, maxListed))
	}
	if dynamicHits > maxListed {
		rep.Blindspots = append(rep.Blindspots, fmt.Sprintf("%d dynamic calls in all on walked paths (first %d listed).", dynamicHits, maxListed))
	}
	sort.SliceStable(rep.Findings, func(i, j int) bool {
		a, b := rep.Findings[i], rep.Findings[j]
		if a.RuleID != b.RuleID {
			return a.RuleID < b.RuleID
		}
		if a.Path[0].File != b.Path[0].File {
			return a.Path[0].File < b.Path[0].File
		}
		return a.Path[0].Line < b.Path[0].Line
	})
}

// enclosing returns the innermost callable whose range holds line.
func enclosing(syms []model.Symbol, line int) (int64, bool) {
	var best model.Symbol
	found := false
	for _, s := range syms {
		if s.Range.Start.Line <= line && line <= s.Range.End.Line {
			if !found || s.Range.End.Line-s.Range.Start.Line < best.Range.End.Line-best.Range.Start.Line {
				best, found = s, true
			}
		}
	}
	return best.ID, found
}
