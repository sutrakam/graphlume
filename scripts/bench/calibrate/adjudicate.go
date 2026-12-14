package main

import (
	"sort"

	"github.com/sutrakam/graphlume/internal/calibration"
	"github.com/sutrakam/graphlume/internal/registry"
)

// Verdict of one heuristic edge against compiler truth.
type Verdict int

const (
	Unadjudicable Verdict = iota // no compiler fact for this name at this line
	Correct
	Wrong
)

type siteKey struct {
	file string
	line int
}

// Adjudicate scores each heuristic edge against the compiler's single callee
// at the same call site.
//
//   - A CALLS edge is adjudicable when the compiler resolved a call of the same
//     name on that line; it is correct when the definition is the same (FQN and
//     file).
//   - An INSTANTIATES edge points at a class. The compiler import also records
//     a constructor site against the class symbol itself, so the edge is
//     correct when a truth callee in the edge's file has the class's name and
//     is the class (CalleeFQN == DstFQN) or its same-named constructor symbol
//     (DstFQN plus "." plus the name). It is wrong when a callee of the same
//     name points at a different FQN (another class). Every other callee on the
//     line (a method of the class, an unrelated call) says nothing about this
//     construction and leaves the edge unadjudicable.
//   - Anything else is unadjudicable, and counts against coverage, not
//     precision.
func Adjudicate(edges []registry.HeuristicEdge, truth []registry.TruthCallSite) []Verdict {
	bySite := map[siteKey][]registry.TruthCallSite{}
	for _, t := range truth {
		k := siteKey{t.CallerFile, t.CallerLine}
		bySite[k] = append(bySite[k], t)
	}
	out := make([]Verdict, len(edges))
	for i, e := range edges {
		sites := bySite[siteKey{e.File, e.Line}]
		switch e.Kind {
		case "INSTANTIATES":
			for _, t := range sites {
				if t.CalleeName != e.DstName {
					continue
				}
				if sameType(e.DstFQN, t.CalleeFQN, t.CalleeName) {
					out[i] = Correct
					break
				}
				out[i] = Wrong
			}
		default:
			for _, t := range sites {
				if t.CalleeName != e.DstName {
					continue
				}
				if t.CalleeFQN == e.DstFQN && t.CalleeFile == e.DstFile {
					out[i] = Correct
				} else {
					out[i] = Wrong
				}
				break
			}
		}
	}
	return out
}

// sameType says whether an INSTANTIATES edge and a compiler callee name the
// same class: equal FQNs, or the constructor symbol on either side (the
// compiler may record the class and the resolver the constructor, or the
// reverse). Another part of a partial class, or a generic twin declared in
// another file, has a different FQN (it carries its file) and stays Wrong:
// an FQN does not carry type arity, so the two cannot be told apart here.
func sameType(edgeFQN, calleeFQN, name string) bool {
	return edgeFQN == calleeFQN || calleeFQN == edgeFQN+"."+name || edgeFQN == calleeFQN+"."+name
}

// RepoEvidence is one repository's adjudicated edges.
type RepoEvidence struct {
	Repo     string
	Edges    []registry.HeuristicEdge
	Verdicts []Verdict
}

// Cells groups the evidence of every repository into (language, reason)
// cells. oracle names the languages the corpus has a compiler oracle for; the
// observed tier of a cell is the tier the resolver gave most of its edges
// (ties go to the weaker tier, so a tie never promotes).
func Cells(evidence []RepoEvidence, oracle map[string]bool) []calibration.Cell {
	type key struct{ lang, reason string }
	counts := map[key]map[string]*calibration.RepoCount{}
	tiers := map[key]map[string]int{}
	for _, ev := range evidence {
		for i, e := range ev.Edges {
			k := key{e.Language, e.Reason}
			if counts[k] == nil {
				counts[k] = map[string]*calibration.RepoCount{}
				tiers[k] = map[string]int{}
			}
			rc := counts[k][ev.Repo]
			if rc == nil {
				rc = &calibration.RepoCount{Repo: ev.Repo}
				counts[k][ev.Repo] = rc
			}
			switch ev.Verdicts[i] {
			case Correct:
				rc.Correct++
			case Wrong:
				rc.Wrong++
			default:
				rc.Unadjudicable++
			}
			tiers[k][e.Confidence]++
		}
	}
	var out []calibration.Cell
	for k, repos := range counts {
		c := calibration.Cell{Language: k.lang, Reason: k.reason, Oracle: oracle[k.lang]}
		best := -1
		for _, t := range []string{calibration.TierLow, calibration.TierMedium, calibration.TierHigh} {
			if n := tiers[k][t]; n > best {
				best, c.Observed = n, t
			}
		}
		for _, rc := range repos {
			c.Repos = append(c.Repos, *rc)
		}
		sort.Slice(c.Repos, func(i, j int) bool { return c.Repos[i].Repo < c.Repos[j].Repo })
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Language != out[j].Language {
			return out[i].Language < out[j].Language
		}
		return out[i].Reason < out[j].Reason
	})
	return out
}
