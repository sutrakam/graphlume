package taint

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// walkReference is walk as it was before the step arena: every queued item
// carries a copy of its whole path. It is kept, in a test file only, as the
// reference walk_equivalence_test.go compares walk against. A deliberate
// change to what walk reports must be made here too, or this reference and
// its test retired once the arena walk has its own coverage.
func walkReference(ctx context.Context, sg subgraph, rules []Rule, opts Options, rep *Report) {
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
		id   int64
		path []FlowStep
		conf model.Confidence
	}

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

			visited := map[int64]bool{srcID: true}
			queue := []item{{id: srcID, path: []FlowStep{stepFor(src, "source")}, conf: Ceiling}}
			states := 0
			for len(queue) > 0 {
				if states >= opts.MaxStatesPerSource {
					budgetHits++
					if budgetHits <= maxListed {
						rep.Blindspots = append(rep.Blindspots, fmt.Sprintf("%s from %s: stopped after %d definitions "+
							"(max_states_per_source); paths beyond are unverified.", ri.rule.ID, src.Name, states))
					}
					break
				}
				cur := queue[0]
				queue = queue[1:]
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
					p := append(append([]FlowStep(nil), cur.path...),
						FlowStep{File: h.site.File, Line: h.site.Line, Symbol: h.sink, Kind: "sink"})
					// Matched on the call's text, not on a binding.
					addFinding(p, weaker(cur.conf, model.ConfidenceMedium), h.sink)
				}

				if len(cur.path)-1 >= opts.MaxCallDepth {
					if len(sg.adj[cur.id]) > 0 {
						depthHits++
						if depthHits <= maxListed {
							rep.Blindspots = append(rep.Blindspots, fmt.Sprintf("%s from %s: depth %d reached at %s; "+
								"calls beyond are unverified.", ri.rule.ID, src.Name, opts.MaxCallDepth, cur.path[len(cur.path)-1].Symbol))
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
						addFinding(append(append([]FlowStep(nil), cur.path...), stepFor(dst, "sink")), conf, sink)
						continue
					}
					queue = append(queue, item{
						id:   dst.ID,
						path: append(append([]FlowStep(nil), cur.path...), stepFor(dst, "propagate")),
						conf: conf,
					})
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
