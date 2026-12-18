package mcp

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// ---------------------------------------------------------------- budget
//
// AN AGENT THAT KNOWS WHAT IT CAN SPEND SHOULD BE ABLE TO SAY SO.
//
// Every answer ends with an estimate of its own size, and the reading actions
// that return ranked rows (search, callers, callees, impact, context) take
// budget=<tokens>. The rows are cut from the tail of the ranking the action
// already produced, one whole row at a time, never inside one. The header (the
// summary, the notes, the provenance) is never cut: it is what tells the
// reader how far to trust what is left, and the cut itself is reported there
// as INCOMPLETE with the number of rows left out.

// budgetActions are the front-door actions whose budget is applied by
// cutting rows from the finished answer (cutToBudget).
var budgetActions = map[string]bool{
	"search": true, "callers": true, "callees": true, "impact": true,
	"context": true, "task": true, "task_context": true,
}

// budget is the one front-door name for "most tokens this answer may use".
// Three actions bound their answer as they build it rather than by cutting
// rows from it, and read the same budget: pack and handoff fill it, and the
// review view of changes passes it on to the changes tool, whose argument
// has the same name. Any other action refuses a budget instead of ignoring
// it, so a caller never believes an answer was bounded when it was not.
var assemblyBudgetActions = map[string]bool{"pack": true, "handoff": true}

// readsBudget reports whether the front-door action reads budget.
func readsBudget(action string, args frontdoorArgs) bool {
	switch {
	case budgetActions[action], assemblyBudgetActions[action]:
		return true
	case action == "changes":
		return strings.EqualFold(strings.TrimSpace(args.View), "review")
	}
	return false
}

// answerBudget is the budget pack and handoff fill: budget, or max_tokens,
// its older name on those two actions, when budget is not given.
func answerBudget(args frontdoorArgs) int {
	if args.Budget != 0 {
		return args.Budget
	}
	return args.MaxTokens
}

type budgetKey struct{}

// withBudget carries a caller's budget (tokens) to respond, which is where an
// answer is finished: the cut must happen before the session dedup records
// what the agent received, so it cannot be applied to the finished answer.
func withBudget(ctx context.Context, tokens int) context.Context {
	if tokens <= 0 {
		return ctx
	}
	return context.WithValue(ctx, budgetKey{}, tokens)
}

func budgetFrom(ctx context.Context) int {
	n, _ := ctx.Value(budgetKey{}).(int)
	return n
}

// etagLineReserve is the room kept for the etag line the front door adds
// after the answer is finished, so a budgeted answer still fits with it.
const etagLineReserve = 32

// tokenEstimateLine is the size line of an answer's metadata, counting itself
// and the whole answer it stands in.
func tokenEstimateLine(bodyBytes int) string {
	n := int(EstimateTokens(int64(bodyBytes)))
	for range 3 {
		line := fmt.Sprintf("~%d tokens (estimate)\n", n)
		m := int(EstimateTokens(int64(bodyBytes + len(line))))
		if m == n {
			return line
		}
		n = m
	}
	return fmt.Sprintf("~%d tokens (estimate)\n", n)
}

// cutToBudget drops rows from the tail until the rendered answer fits tokens.
// Rows keep the order the action ranked them in; a row is kept whole or not at
// all. With nothing left that fits, the header still stands.
func (r *Response) cutToBudget(tokens int) bool {
	if tokens <= 0 || len(r.Items) == 0 {
		return false
	}
	limit := tokens*bytesPerTokenEstimate - etagLineReserve
	all := r.Items
	fits := func(n int) bool {
		probe := *r
		probe.Items = all[:n]
		if r.Page != nil {
			// The page sentence and cursor are part of what is rendered.
			pg := *r.Page
			probe.Page = &pg
			probe.syncPage()
		}
		if n < len(all) {
			cut := len(all) - n
			note := fmt.Sprintf(
				"INCOMPLETE: %d of %d rows were cut to fit budget=%d tokens, from the end of the ranking; raise budget or narrow the query to see them.",
				cut, len(all), tokens)
			probe.Notes = append(append([]string(nil), probe.Notes...), note)
			if !strings.HasPrefix(probe.Summary, leadIncomplete) && !strings.HasPrefix(probe.Summary, leadUnknown) &&
				!strings.HasPrefix(probe.Summary, leadUnreliable) && !strings.HasPrefix(probe.Summary, leadUnverified) {
				probe.Summary = leadIncomplete + " — " + fmt.Sprintf("%d rows cut to fit budget=%d tokens. ", cut, tokens) + probe.Summary
			}
		}
		return len(probe.RenderText()) <= limit
	}
	if fits(len(all)) {
		return false
	}
	var keep int
	if r.groupSites {
		// Grouped rows are not monotonic in size: the row that makes five
		// share a reason, or two share a file, can make the text shorter. A
		// binary search over such a predicate still returns a count that
		// fits, but not always the largest, so count down instead. A page is
		// 200 rows at most and a render is microseconds.
		for keep = len(all) - 1; keep > 0 && !fits(keep); keep-- {
		}
	} else {
		keep = sort.Search(len(all), func(n int) bool { return !fits(n + 1) })
	}
	r.Items = all[:keep]
	// A paged answer continues after the last row kept, not the last row
	// before the cut: the cursor and next offset follow what was returned.
	r.syncPage()
	cut := len(all) - keep
	r.markTruncated(fmt.Sprintf("budget of %d tokens reached", tokens))
	r.Notes = append(r.Notes, fmt.Sprintf(
		"INCOMPLETE: %d of %d rows were cut to fit budget=%d tokens, from the end of the ranking; raise budget or narrow the query to see them.",
		cut, len(all), tokens))
	if !strings.HasPrefix(r.Summary, leadIncomplete) && !strings.HasPrefix(r.Summary, leadUnknown) &&
		!strings.HasPrefix(r.Summary, leadUnreliable) && !strings.HasPrefix(r.Summary, leadUnverified) {
		r.Summary = leadIncomplete + " — " + fmt.Sprintf("%d rows cut to fit budget=%d tokens. ", cut, tokens) + r.Summary
	}
	return true
}
