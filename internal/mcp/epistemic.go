package mcp

import (
	stdctx "context"
	"fmt"
	"sort"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Epistemic states of an impact or context answer.
const (
	epistemicExact      = "exact"
	epistemicLowerBound = "lower-bound"
)

// setEpistemic judges an answer about the given member names from the calls the
// index could not attribute (the unresolved_members view). It sets Epistemic
// and Causes on r; when the lookup fails it sets nothing, since a claim of
// "exact" made without having looked would be the overclaim this field exists
// to prevent.
func (s *Server) setEpistemic(ctx stdctx.Context, r *Response, runID int64, names []string) {
	if s.deps.Registry == nil || len(names) == 0 {
		return
	}
	seen := map[string]bool{}
	uniq := names[:0:0]
	for _, n := range names {
		if n != "" && !seen[n] {
			seen[n] = true
			uniq = append(uniq, n)
		}
	}
	gaps, err := s.deps.Registry.UnresolvedMembers(ctx, runID, uniq)
	if err != nil {
		return
	}
	if len(gaps) == 0 {
		r.Epistemic = epistemicExact
		return
	}
	r.Epistemic = epistemicLowerBound
	ordered := make([]string, 0, len(gaps))
	for n := range gaps {
		ordered = append(ordered, n)
	}
	sort.Strings(ordered)
	const maxCauses = 5
	for i, n := range ordered {
		if i == maxCauses {
			r.Causes = append(r.Causes, fmt.Sprintf("%d more name(s) have calls the index could not attribute", len(ordered)-maxCauses))
			break
		}
		g := gaps[n]
		if g.Unresolved > 0 {
			r.Causes = append(r.Causes, fmt.Sprintf(
				"%d call(s) of %s are on a receiver the index could not bind, so their callers are not listed", g.Unresolved, n))
		}
		if g.Ambiguous > 0 {
			r.Causes = append(r.Causes, fmt.Sprintf(
				"%d call(s) of %s match more than one overload and are not attributed to any", g.Ambiguous, n))
		}
	}
}

// overloadChoice marks an answer about one overload when calls of the name
// were bound to one of its overloads by choice (registry.OverloadChoices): the
// first line says AMBIGUOUS, and the answer is a lower bound, since any of
// those calls may reach another overload than the one it is listed under. A
// failed read marks nothing.
func (s *Server) overloadChoice(ctx stdctx.Context, r *Response, runID int64, target registry.SymbolCandidate) {
	if s.deps.Registry == nil || target.FQN == "" || !callableKind(target.Kind) {
		return
	}
	n, err := s.deps.Registry.OverloadChoices(ctx, runID, target.FQN)
	if err != nil || n == 0 {
		return
	}
	r.ambiguousClause = fmt.Sprintf("%d call(s) of %s match more than one of its overloads and were bound to "+
		"the first declaration by choice; which overload each one reaches is not known", n, target.Name)
	r.Epistemic = epistemicLowerBound
	r.Causes = append(r.Causes, fmt.Sprintf("%d call(s) of %s were bound to one overload by choice, not by the "+
		"argument types", n, target.Name))
}

// callableKind reports whether a definition of this kind is used by calling
// it, which is what the epistemic claim counts.
func callableKind(kind string) bool {
	switch model.EntityKind(kind) {
	case model.KindFunction, model.KindMethod, model.KindTest:
		return true
	}
	return false
}

// reconcileEpistemic keeps the epistemic claim no stronger than the coverage
// grade. "exact" says every call of the names was attributed, which an
// answer the index grades INCOMPLETE, UNVERIFIED, UNRELIABLE or UNKNOWN cannot
// promise: it becomes a lower bound, with the grade as its cause. So does a
// truncated answer, and one from an index known to be behind HEAD or the
// working tree. An index with no commit to compare (a project outside Git) is
// not known to be behind, and is graded on the rest. Idempotent.
func (r *Response) reconcileEpistemic() {
	if r.Epistemic != epistemicExact {
		return
	}
	if r.Truncated {
		r.pagedBound = r.onlyPaged()
		r.Epistemic = epistemicLowerBound
		r.Causes = append(r.Causes, "the response was truncated, so completeness cannot be claimed")
		return
	}
	if r.staleClause != "" || r.pendingClause != "" || r.captureClause != "" || (r.Provenance != nil && (r.Provenance.Freshness == FreshnessBehind || r.Provenance.Freshness == FreshnessStale)) {
		r.Epistemic = epistemicLowerBound
		r.Causes = append(r.Causes, "the index state is stale or unverified against the working tree")
		return
	}
	if r.Reliability == nil || r.Reliability.Level == ReliabilityGood {
		return
	}
	// Incomplete only because bound calls sit outside any function: each call
	// was attributed, which is all "exact" claims.
	if r.Reliability.everyCallBound {
		return
	}
	r.Epistemic = epistemicLowerBound
	r.Causes = append(r.Causes, fmt.Sprintf(
		"the index's coverage for this answer is graded %s, so every call being attributed cannot be claimed", r.Reliability.Level))
}

// lowerBoundClause is the first-line clause of a lower-bound answer.
const lowerBoundClause = "some calls could not be attributed, so callers may be missing (epistemic: lower-bound)"
