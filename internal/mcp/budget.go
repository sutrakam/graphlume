package mcp

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// ---------------------------------------------------------------- budget
//
// AN AGENT THAT KNOWS WHAT IT CAN SPEND SHOULD BE ABLE TO SAY SO.
//
// Every answer ends with an estimate of its own size, and the reading actions
// that return rows (budgetActions) take
// budget=<tokens>. The rows are cut from the tail of the ranking the action
// already produced, one whole row at a time. The header (the summary, the trust
// notes, the provenance) is never cut: it is what tells the reader how far to
// trust what is left, and the cut itself is reported there as INCOMPLETE with
// the number of rows left out. context's max_tokens and changes' budget bound
// the whole answer the same way (Response.limit). See fitBudget.

// budgetActions are the front-door actions whose budget is applied by
// cutting rows from the finished answer (cutToBudget).
var budgetActions = map[string]bool{
	"search": true, "callers": true, "callees": true, "impact": true,
	"context": true, "task": true, "task_context": true,
	"symbol": true, "definition": true, "read_symbol": true, "explore": true, "inspect": true,
	"references": true, "refs": true, "memory_search": true, "batch": true,
}

// budgetActionNames is the actions a budget is read by, as an answer that
// refuses one names them.
const budgetActionNames = "search, symbol, read_symbol, explore, callers, callees, references, impact, context, " +
	"memory_search, batch, pack, handoff or changes"

// budget is the one front-door name for "most tokens this answer may use".
// Three actions read the same budget without going through budgetActions: pack
// and handoff fill it as they build their answer, and changes passes it on to
// the changes tool, whose argument has the same name. Any other action refuses a budget instead of ignoring
// it, so a caller never believes an answer was bounded when it was not.
var assemblyBudgetActions = map[string]bool{"pack": true, "handoff": true}

// readsBudget reports whether the front-door action reads budget.
func readsBudget(action string) bool {
	return budgetActions[action] || assemblyBudgetActions[action] || action == "changes"
}

// answerBudget is the budget pack and handoff fill: budget, or max_tokens,
// its older name on those two actions, when budget is not given.
func answerBudget(args frontdoorArgs) int {
	if args.Budget != 0 {
		return args.Budget
	}
	return args.MaxTokens
}

// shrinkToBudget gives up detail about the answer's one row until the answer
// fits: its source, for its signature, for its name and place alone. Half a
// body is worse than none: it reads as the whole of a shorter one, and an edit
// made from it deletes the rest. It reports whether anything was given up.
func (r *Response) shrinkToBudget(tokens int, signature string) bool {
	if tokens <= 0 || len(r.Items) != 1 {
		return false
	}
	limit := tokens*bytesPerTokenEstimate - etagLineReserve
	full := len(r.RenderText())
	if full <= limit {
		return false
	}
	r.wholeExcerpt = false
	r.markTruncated(fmt.Sprintf("budget of %d tokens reached", tokens))
	note := len(r.Notes)
	r.Notes = append(r.Notes, "")
	for _, sh := range []struct{ excerpt, what string }{{signature, "its signature"}, {"", "its place"}} {
		r.Items[0].Excerpt = sh.excerpt
		r.Notes[note] = fmt.Sprintf("INCOMPLETE: only %s is shown to fit budget=%d; the whole takes about %d tokens.",
			sh.what, tokens, EstimateTokens(int64(full+etagLineReserve)))
		if len(r.RenderText()) <= limit {
			break
		}
	}
	return true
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

// answerLimit is a token budget an answer is held to, and the argument a caller
// changes to move it.
type answerLimit struct {
	tokens int
	arg    string // "budget" or "max_tokens"

	// given is set when the caller named the figure, clear for a default.
	given bool

	// floor keeps the first row whatever the budget: a page with no row gives
	// its cursor nothing to move past, so following it would never end. An
	// answer its header and first row put over the budget says so.
	floor bool
}

// cutToBudget is fitBudget for a budget given as budget=<tokens>, with nothing
// to recompute between cuts. It reports whether rows were cut.
func (r *Response) cutToBudget(tokens int) bool {
	before := len(r.Items)
	r.fitBudget(answerLimit{tokens: tokens, arg: "budget", given: true}, nil)
	return len(r.Items) < before
}

// Bounds fitBudget squeezes the text around the rows to, in the order it
// uses them. rowShare is the part of a budget the rows are owed: notes are
// shortened until what is not a row takes no more than the rest.
const (
	squeezedNoteBytes  = 240
	squeezedWhyBytes   = 110
	minRowExcerptBytes = 160
	rowShare           = 2
	// noteShare is the part of a budget the caller named that its notes may
	// take whole while rows are being cut.
	noteShare = 8
	// foldedNoteBytes is what each note keeps when they are folded into one
	// line, tersePartBytes what it, a row's reason and the lines around the
	// rows keep when no row would fit otherwise.
	foldedNoteBytes = 90
	tersePartBytes  = 60
)

// fitBudget brings the rendered answer, framing included, inside l.
//
// WHAT GOES FIRST IS WHAT SAYS LEAST ABOUT TRUST. In order: the notes that
// only explain a choice (detailNotes: why a candidate was left out), the tail
// of long row reasons, long notes shortened, the stable block, and then rows
// from the end of the ranking. A note that says how far to trust the answer is
// shortened but never dropped, and neither is the first line's marker. Every
// one of these is said in the answer, and the rows cut can be read: through
// next_cursor where the answer is paged, else by raising the argument named.
//
// NOTES DO NOT CROWD OUT THE ROWS THEY ARE ABOUT. A caller that named a budget
// has the notes folded into one line, the opening of each, when they would take
// more than their share; any answer does before its first row is given up, and
// the advice and the reasons behind its verdict go then too (terse), as they do
// where that doubles the rows a named budget holds. An answer
// with no row left says which budget would hold one.
//
// settle recomputes what depends on the rows kept (the verdict, the lead); it
// runs for every size tried, so the size measured is the size sent.
func (r *Response) fitBudget(l answerLimit, settle func(*Response)) {
	if l.tokens <= 0 {
		return
	}
	limit := l.tokens*bytesPerTokenEstimate - etagLineReserve
	if len(r.RenderText()) <= limit {
		return
	}
	src := *r
	all := src.Items
	src.Notes = slices.Clone(src.Notes)
	var left []string // what was left out besides rows

	// try leaves r holding the first n rows and returns its rendered size.
	// need, when set, is the size that would hold a first row.
	try := func(n, need int) int {
		*r = src
		r.Items = all[:n:n]
		r.Notes = slices.Clone(src.Notes)
		r.Causes = slices.Clone(src.Causes)
		if src.Page != nil {
			pg := *src.Page
			r.Page = &pg
		}
		if len(left) > 0 {
			r.Notes = append(r.Notes, fmt.Sprintf("Left out to fit %s=%d: %s. Raise %s to see it.",
				l.arg, l.tokens, strings.Join(left, ", "), l.arg))
		}
		if n < len(all) {
			r.recordOmission(src.Omitted, all)
			r.syncPage()
			r.markTruncated(fmt.Sprintf("budget of %d tokens reached", l.tokens))
			how := fmt.Sprintf("raise %s or narrow the query to see them", l.arg)
			switch {
			case need > 0:
				how = fmt.Sprintf("repeat the call with %s=%d or more", l.arg, need)
			case r.NextCursor != "":
				how = fmt.Sprintf("pass next_cursor as cursor to read them, or raise %s", l.arg)
			}
			r.Notes = append(r.Notes, fmt.Sprintf("INCOMPLETE: %d of %d rows were cut to fit %s=%d tokens; %s.",
				len(all)-n, len(all), l.arg, l.tokens, how))
		}
		if settle != nil {
			settle(r)
		} else if lead := r.lead(); !strings.HasPrefix(r.Summary, lead) {
			r.Summary = lead + r.Summary
		}
		return len(r.RenderText())
	}
	fits := func(n int) bool { return try(n, 0) <= limit }

	// The explanations go one at a time, the longest first, and only as many
	// as it takes.
	var details []int
	for i, n := range src.Notes {
		if src.detailNotes[n] {
			details = append(details, i)
		}
	}
	sort.SliceStable(details, func(i, j int) bool { return len(src.Notes[details[i]]) > len(src.Notes[details[j]]) })
	gone := map[int]bool{}
	notes := src.Notes
	for _, i := range details {
		gone[i] = true
		src.Notes = nil
		for j, n := range notes {
			if !gone[j] {
				src.Notes = append(src.Notes, n)
			}
		}
		left = []string{pluralCount(len(gone), "note") + " on what was left out and why"}
		if fits(len(all)) {
			return
		}
	}
	if src.clipWhy {
		all = slices.Clone(all)
		for i := range all {
			all[i].Why = clip(all[i].Why, squeezedWhyBytes)
		}
		if fits(len(all)) {
			return
		}
	}

	squeezes := []func(){
		func() { src.shortenNotes(maxNoteBytesUnderPressure, shortenedForBudgetSuffix) },
		func() { src.shortenNotes(squeezedNoteBytes, shortenedForBudgetSuffix) },
		src.foldRiskFactors,
	}
	unshortened := src.Notes
	fold := func(each int) func() {
		return func() { src.Notes = foldNotes(unshortened, each, l) }
	}
	if l.given {
		squeezes = append(squeezes, fold(foldedNoteBytes))
	}
	if src.Stable != nil {
		squeezes = append(squeezes, func() {
			src.Stable = nil
			left = append(left, "the stable_context block (do_not_read, hotspots)")
		})
	}
	crowded := func() bool {
		notes := 0
		for _, n := range src.Notes {
			notes += len(n)
		}
		return try(0, 0) > limit/rowShare || (l.given && notes > limit/noteShare)
	}
	// What is given up for the sake of a first row.
	lastResort := []func(){fold(foldedNoteBytes), func() {
		fold(tersePartBytes)()
		src.terse = true
		all = slices.Clone(all)
		for i := range all {
			all[i].Why = clip(all[i].Why, tersePartBytes)
		}
	}}
	squeeze := func() bool {
		if len(squeezes) == 0 {
			return false
		}
		squeezes[0]()
		squeezes = squeezes[1:]
		return true
	}
	for !fits(len(all)) && crowded() && squeeze() {
	}
	squeezes = append(squeezes, lastResort...)
	if len(all) == 0 {
		for !fits(0) && squeeze() {
		}
		if n := try(0, 0); n > limit {
			r.overBudget(l, n)
		}
		return
	}

	// Rows are not monotonic in size: the row that makes five share a tag or a
	// reason, or two share a file, can make the text shorter, and the last one
	// takes the lines on what was cut with it. A binary search over such a
	// predicate still returns a count that fits, but not always the largest, so
	// count down instead. A page is 200 rows at most and a render is
	// microseconds.
	most := func() int {
		n := len(all)
		for n > 0 && !fits(n) {
			n--
		}
		return n
	}
	keep := most()
	for keep == 0 && squeeze() {
		keep = most()
	}
	if l.given && keep > 0 && keep < len(all) {
		// The last resort is also worth it when it doubles the rows.
		was, wasAll, wasLeft := src, all, left
		for squeeze() {
		}
		if n := most(); n >= 2*keep {
			keep = n
		} else {
			src, all, left = was, wasAll, wasLeft
		}
	}
	if keep > 0 {
		try(keep, 0)
		return
	}

	// Not even the first row fits. Its source is what can be shortened.
	one := try(1, 0)
	if ex := all[0].Excerpt; ex != "" && (l.floor || one-len(ex)+minRowExcerptBytes <= limit) {
		all = slices.Clone(all)
		room := max(minRowExcerptBytes, limit-(one-len(ex))-2*len("… (truncated)"))
		all[0].Excerpt = boundExcerpt(ex, Limits{MaxExcerptBytes: room})
		one = try(1, 0)
	}
	switch {
	case one <= limit:
	case l.floor:
		r.overBudget(l, one)
	default:
		// The size of an answer with one row, and room for the figures in it
		// to be longer.
		try(0, int(EstimateTokens(int64(one+etagLineReserve)))+16)
	}
}

// riskFactor is a note that gives one term of a risk score and what it means.
var riskFactor = regexp.MustCompile(`^\s+(\w+ \([+-]\d+\)): `)

// foldRiskFactors says the terms of a risk score on one line, without what
// each means.
func (r *Response) foldRiskFactors() {
	var kept, factors []string
	at := 0
	for _, n := range r.Notes {
		if m := riskFactor.FindStringSubmatch(n); m != nil {
			if factors == nil {
				at = len(kept)
				kept = append(kept, "")
			}
			factors = append(factors, m[1])
			continue
		}
		kept = append(kept, n)
	}
	if factors != nil {
		kept[at] = "Risk factors: " + strings.Join(factors, ", ") + "."
		r.Notes = kept
	}
}

// foldNotes is notes as one line, the first each bytes of every one, so that
// what limits an answer is still named in it. A note that is the way to the
// rest of something (an id, a cursor) is kept as it is.
func foldNotes(notes []string, each int, l answerLimit) []string {
	short := Response{Notes: notes}
	short.foldRiskFactors()
	var whole, folded []string
	for _, n := range short.Notes {
		if strings.Contains(n, "sandbox_id") || strings.Contains(n, "cursor=") {
			whole = append(whole, n)
			continue
		}
		folded = append(folded, strings.TrimSuffix(clip(strings.TrimSpace(n), each), "."))
	}
	if len(folded) == 0 {
		return whole
	}
	return append([]string{fmt.Sprintf("Cut short to fit %s=%d: %s. Raise %s for the whole of each.",
		l.arg, l.tokens, strings.Join(folded, "; "), l.arg)}, whole...)
}

// terseForm is r with the lines around its rows at their shortest: every word
// that says how far to trust it (the first line, epistemic, freshness, the
// verdict and its counts) and none of the reasons and advice under them.
func (r *Response) terseForm() *Response {
	t := *r
	t.TruncatedReason = clip(t.TruncatedReason, tersePartBytes)
	t.Omitted = nil // the note on the rows cut counts them
	if n := len(t.Causes); n > 0 {
		t.Causes = nil
		t.Epistemic += " (" + pluralCount(n, "cause") + ")"
	}
	if t.Verdict != nil {
		v := *t.Verdict
		v.Signals, v.NextStep = nil, ""
		t.Verdict = &v
	}
	if t.Provenance != nil && t.Provenance.Caveat != "" {
		p := *t.Provenance
		p.Caveat, p.staleCaveat = clip(p.shownCaveat(), tersePartBytes), ""
		t.Provenance = &p
	}
	return &t
}

// overBudget says that size bytes, the least this answer can be, are more than
// the budget it was given.
func (r *Response) overBudget(l answerLimit, size int) {
	const format = "%s=%d is less than this answer's minimum: its summary, trust notes and first row take ~%d tokens, and are sent whole."
	size += len("note: \n") + len(format) + len(l.arg)
	r.Notes = append(r.Notes, fmt.Sprintf(format, l.arg, l.tokens, EstimateTokens(int64(size))))
}

// addDetail adds a note that explains a choice the tool made and says nothing
// about how far to trust the answer, so a tight budget may leave it out.
func (r *Response) addDetail(notes ...string) {
	for _, n := range notes {
		n = clipEchoed(n)
		if r.detailNotes == nil {
			r.detailNotes = map[string]bool{}
		}
		r.detailNotes[n] = true
		r.Notes = append(r.Notes, n)
	}
}
