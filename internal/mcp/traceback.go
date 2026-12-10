package mcp

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/hotspots"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/tracelookup"
)

// Flow verdicts: the three answers flow_verdict gives.
const (
	flowFound  = "FOUND"
	flowNoFlow = "NO_FLOW"
	flowUnk    = "UNKNOWN"
)

// FlowVerdict is flow_verdict's answer. NO_FLOW is only given when the index
// had nothing it could not follow; otherwise the verdict is UNKNOWN and Gaps
// names each reason.
type FlowVerdict struct {
	Verdict string   `json:"verdict"`
	Gaps    []string `json:"gaps,omitempty"`
}

// applyFlowVerdict turns a finished trace answer into a verdict. A found route
// is FOUND. No route is NO_FLOW only when the index bound every call it could
// see, the language is well covered and the search was not cut short; any
// unbound call, coverage shortfall or cap makes it UNKNOWN, and each is named.
func applyFlowVerdict(resp *Response, found bool, depth int, capped bool) {
	v := &FlowVerdict{}
	if found {
		v.Verdict = flowFound
		if r := resp.Reliability; r != nil && r.Level != ReliabilityGood {
			v.Gaps = append(v.Gaps, fmt.Sprintf("the index covers this language %s, so the route may be one of several or stronger than shown", r.Level))
		}
		resp.Summary = "FOUND: " + resp.Summary
		resp.Flow = v
		return
	}
	if b := resp.Boundary; b != nil {
		for _, st := range b.Sites {
			v.Gaps = append(v.Gaps, fmt.Sprintf("unbound call to %s at %s:%d in %s (%d definition(s) of that name, none followed)",
				st.Call, st.Path, st.Line, st.In, st.CandidateCount))
		}
		if b.Truncated {
			v.Gaps = append(v.Gaps, "the region reachable from the start was cut short; more unbound calls may exist")
		}
	}
	if r := resp.Reliability; r != nil && r.Level != ReliabilityGood {
		reason := "the index's coverage of this language is " + string(r.Level)
		if len(r.Reasons) > 0 {
			reason += ": " + r.Reasons[0]
		}
		v.Gaps = append(v.Gaps, reason)
	}
	if capped {
		v.Gaps = append(v.Gaps, "the search reached a limit")
	}
	if len(v.Gaps) > 0 {
		v.Verdict = flowUnk
		resp.Summary = fmt.Sprintf("UNKNOWN: no route was found within %d hop(s), but the index has %d coverage gap(s) a route could pass through: %s. %s",
			depth, len(v.Gaps), strings.Join(v.Gaps, "; "), "This is not NO_FLOW.")
	} else {
		v.Verdict = flowNoFlow
		resp.Summary = fmt.Sprintf("NO_FLOW: no route within %d hop(s), and no unbound call, coverage shortfall or search limit could hide one. %s",
			depth, resp.Summary)
	}
	resp.Flow = v
}

const tracebackHotspotWait = 3 * time.Second

// suspect is one owned frame scored as a likely root cause.
type suspect struct {
	frame   tracelookup.Frame
	score   int
	reasons []string
}

// rankSuspects replaces the owned-frame items of a resolved trace with
// suspects ranked by how likely each is to hold the fault: how close it is to
// the failure, whether its file changed recently, and whether any test covers
// it. Every reason is named; a signal the index could not read is a note, not
// a guess.
func (s *Server) rankSuspects(ctx context.Context, runID int64, resp *Response, rep tracelookup.Report) {
	var changed map[string]hotspots.Hotspot
	hrep, ready, err := s.rankHotspotsFor(ctx, runID, hotspots.Options{Limit: 500, CommitWindow: hotspotAdvisoryWindow}, tracebackHotspotWait, nil)
	switch {
	case err != nil || !ready || hrep == nil:
		resp.Notes = append(resp.Notes, "Recent changes could not be read, so suspects are ranked without them.")
	default:
		changed = make(map[string]hotspots.Hotspot, len(hrep.Hotspots))
		for _, h := range hrep.Hotspots {
			changed[h.Path] = h
		}
	}

	var sus []*suspect
	seen := map[string]bool{}
	for _, sec := range rep.Sections {
		for _, f := range sec.Frames {
			if f.Status != tracelookup.StatusOwned {
				continue
			}
			key := fmt.Sprintf("%s:%d:%d", f.Path, f.SymbolID, f.Line)
			if f.SymbolID != 0 {
				key = fmt.Sprintf("%d", f.SymbolID)
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			sc := &suspect{frame: f}
			if f.Section == 0 && f.Position == 0 {
				sc.score += 3
				sc.reasons = append(sc.reasons, "innermost frame of the failure")
			} else if f.Position < 3 {
				sc.score++
			}
			if h, ok := changed[f.Path]; ok && h.Commits > 0 {
				sc.score += 2
				sc.reasons = append(sc.reasons, fmt.Sprintf("file changed in %d of the last %d commits", h.Commits, hotspotAdvisoryWindow))
			}
			switch {
			case len(f.Tests) > 0:
				sc.reasons = append(sc.reasons, fmt.Sprintf("%d test(s) cover it", len(f.Tests)))
			case f.TestsNote == "" && f.SymbolID != 0:
				sc.score += 2
				sc.reasons = append(sc.reasons, "no test covers it")
			default:
				sc.reasons = append(sc.reasons, "test coverage not checked")
			}
			sus = append(sus, sc)
		}
	}
	if len(sus) == 0 {
		return
	}
	sort.SliceStable(sus, func(i, j int) bool { return sus[i].score > sus[j].score })

	kept := resp.Items[:0:0]
	for _, it := range resp.Items {
		if it.Kind != "suspect" && it.Kind != "owned_frame" {
			kept = append(kept, it)
		}
	}
	ranked := make([]Item, 0, len(sus))
	for i, sc := range sus {
		it := stackFrameItem(sc.frame, "ranked_suspect")
		it.Why = fmt.Sprintf("rank %d of %d (%s); %s", i+1, len(sus), strings.Join(sc.reasons, ", "), it.Why)
		ranked = append(ranked, it)
	}
	resp.Items = append(ranked, kept...)
	top := sus[0].frame
	name := top.Symbol
	if name == "" {
		name = "top-level code"
	}
	resp.Summary = fmt.Sprintf("Top suspect: %s at %s:%d (%s). %s", name, top.Path, top.Line, strings.Join(sus[0].reasons, ", "), resp.Summary)
}
