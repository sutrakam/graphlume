package check

import (
	"fmt"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// maxOutDegree implements max_out_degree: a definition in scope with more
// distinct dependencies than the limit. Only dependency edges count (see
// policy.DependencyKinds): a type CONTAINS its fields and a test is
// TESTED_BY its subject, and neither makes the definition harder to change.
func maxOutDegree(g *depGraph, r policy.MaxOutDegree) ([]Violation, error) {
	floorConf := floorOf(r.MinConfidence, model.ConfidenceMedium)
	floor := floorConf.Rank()
	// Count first: a definition with no more edges than the limit has no
	// more distinct targets either, so only the few over it are gathered.
	scoped := newMemo(g.files, func(p string) bool { return policy.InScope(r.Scope, p) })
	counts := map[int64]int{}
	for k := range g.edges {
		e := &g.edges[k]
		if e.atLeast(floor) && scoped.get(e.srcFile) {
			counts[e.SrcID]++
		}
	}
	out := map[int64][]int64{}
	// first is an edge of each definition gathered, to name and place it by.
	first := map[int64]*depEdge{}
	for k := range g.edges {
		e := &g.edges[k]
		if counts[e.SrcID] <= r.Limit || !e.atLeast(floor) || !scoped.get(e.srcFile) {
			continue
		}
		if _, ok := first[e.SrcID]; !ok {
			first[e.SrcID] = e
		}
		out[e.SrcID] = append(out[e.SrcID], e.DstID)
	}
	reported := make([]*depEdge, 0, len(first))
	for _, e := range first {
		reported = append(reported, e)
	}
	if err := g.needNames(reported); err != nil {
		return nil, fmt.Errorf("read names: %w", err)
	}
	id := policy.RuleID(policy.RuleMaxOutDegree)
	var vs []Violation
	for srcID, dsts := range out {
		sort.Slice(dsts, func(i, j int) bool { return dsts[i] < dsts[j] })
		distinct := 1
		for i := 1; i < len(dsts); i++ {
			if dsts[i] != dsts[i-1] {
				distinct++
			}
		}
		if distinct <= r.Limit {
			continue
		}
		s := first[srcID]
		vs = append(vs, Violation{
			Rule: policy.RuleMaxOutDegree, RuleID: id, Severity: r.Severity.Or(),
			Confidence: string(floorConf), Path: g.files[s.srcFile], Line: s.srcLine,
			Message: fmt.Sprintf("%s has %d outgoing dependencies (limit %d)", g.srcNameOf(s), distinct, r.Limit),
		})
	}
	sortOutDegree(vs)
	return vs, nil
}

// sortOutDegree orders max_out_degree violations by where they are, then by
// message, whichever read produced them.
func sortOutDegree(vs []Violation) {
	sort.Slice(vs, func(i, j int) bool {
		if vs[i].Path != vs[j].Path {
			return vs[i].Path < vs[j].Path
		}
		if vs[i].Line != vs[j].Line {
			return vs[i].Line < vs[j].Line
		}
		return vs[i].Message < vs[j].Message
	})
}
