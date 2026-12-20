package mcp

import (
	"context"
	"fmt"
	"time"
)

// Answers that follow an agent's edits.
//
// The session an agent works in goes ask, edit, ask again. The index
// changes only when `watch`, a git hook or a manual `index` runs, so the second
// question is answered from the code as it was before the edit: callers that
// no longer exist, a signature that changed, a function the agent just added
// reported as absent. A Refresher closes that: before a tool runs, the files
// changed since the last check are re-indexed, and the answer says which.

// Refresher brings the index up to date with the working tree before a tool
// answers. The server holds a read-only handle on the index; a Refresher has
// its own way to write, so the agent's own connection never can.
type Refresher interface {
	Refresh(ctx context.Context) RefreshOutcome
}

// Invalidator is implemented by a Refresher that can be told the working tree
// just changed, so the next Refresh checks at once instead of waiting out its
// throttle. The editing tools call it after a write: the file they changed no
// longer matches the index, and the agent's next call (often another edit to
// the same file) must see it re-indexed rather than be refused as stale.
type Invalidator interface {
	Invalidate()
}

// answersBeforeRefresh reports whether a tool answers without the edit
// check. handoff does: it reads the working tree itself (git diff and status)
// and maps each changed file on whichever side of the diff the index holds,
// so an index that has not caught up leaves it correct. On a 19,000-file
// repository re-indexing one edited file took 7-13 s, which every handoff
// after an edit waited for. Nor does it start the check in the background:
// measured there, a check running beside each handoff made the next answers
// slower (every read pays for the run's figures while a write is in flight,
// and each finished check reloads the server's caches), p95 13.8 s against
// the 2 s handoff is budgeted. prompt does too: grounding is a hint read
// from the index as it stands, inside a 200 ms budget the check ran ahead
// of, outside it (a 0.15-0.6 s stat walk every few seconds on a 17,700-file
// repository, so a warm p95 of 248 ms with the check and 133 ms without). A
// later call of any other tool runs it.
func answersBeforeRefresh(tool string) bool {
	return tool == "handoff" || tool == "prompt" || tool == hookToolName
}

// invalidateIndex tells the server's Refresher, if it can be told, that a
// file was just written.
func (s *Server) invalidateIndex() {
	if inv, ok := s.deps.Refresher.(Invalidator); ok {
		inv.Invalidate()
	}
}

// RefreshOutcome is what one check found and did.
type RefreshOutcome struct {
	// LastCheck is when the working tree was last compared with the index:
	// by this call, or by an earlier one when this call came too soon after
	// it to check again. Zero when no check has run yet.
	LastCheck time.Time
	// Refreshed are the files this call re-indexed, in the order found.
	Refreshed []string
	// Busy is true when another process (a git hook's background pass, a
	// watcher) was writing the index, so this call did not check.
	Busy bool
	// Pending is how many changed files are still being re-indexed in the
	// background after this call refreshed what its budget allowed. While it
	// is above zero the index is partly behind the code.
	Pending int
	// Err is a check or an update that failed. The answer is then given from
	// the index as it stands, and says so.
	Err error
	// HeldOp names an in-progress git operation (rebase, merge, etc.) when
	// the edit check deferred so conflict markers and intermediate states are
	// not indexed.
	HeldOp string
}

type refreshKey struct{}

func withRefresh(ctx context.Context, o RefreshOutcome) context.Context {
	return context.WithValue(ctx, refreshKey{}, o)
}

func refreshFrom(ctx context.Context) (RefreshOutcome, bool) {
	o, ok := ctx.Value(refreshKey{}).(RefreshOutcome)
	return o, ok
}

// maxRefreshedListed bounds the files named in one answer's provenance. A
// branch switch can change thousands; the count says how many more.
const maxRefreshedListed = 10

// applyRefresh copies what the check found into the provenance block, and
// replaces the "working-tree edits are invisible" caveat when they are not.
func applyRefresh(p *Provenance, o RefreshOutcome) {
	if n := len(o.Refreshed); n > 0 {
		shown := o.Refreshed
		if n > maxRefreshedListed {
			shown = shown[:maxRefreshedListed]
			p.RefreshedMore = n - maxRefreshedListed
		}
		p.RefreshedFiles = append([]string(nil), shown...)
	}
	if !o.LastCheck.IsZero() {
		p.EditsCheckedAt = o.LastCheck.UTC().Format(time.RFC3339)
	}
	p.IndexBusy = o.Busy || o.Pending > 0
	p.RefreshPending = o.Pending
	if o.Pending > 0 && p.Freshness == FreshnessCurrent {
		p.Freshness = FreshnessBehind
	}
	switch {
	case o.HeldOp != "":
		p.Caveat = fmt.Sprintf("index held: %s in progress. ", o.HeldOp) + p.Caveat
	case o.Pending > 0:
		noun := "files are"
		if o.Pending == 1 {
			noun = "file is"
		}
		p.Caveat = fmt.Sprintf("The index is busy: %d changed %s still being re-indexed in the background "+
			"(a large edit, such as a branch switch, is refreshed in steps so one answer never waits for all of "+
			"it). Answers about those files may be out of date; ask again for progress. ", o.Pending, noun) + p.Caveat
	case o.Err != nil:
		p.Caveat = "Checking the working tree for edits failed (" + o.Err.Error() + "), so this answer is from the " +
			"index as it stands. " + p.Caveat
	case o.Busy:
		p.Caveat = "Another process was updating the index, so edits from the last few seconds may not be in this " +
			"answer yet; ask again to pick them up. " + p.Caveat
	case !o.LastCheck.IsZero():
		p.Caveat = editsCheckedCaveat(p, o.LastCheck)
	}
}

// editsSavedPrefix opens editsCheckedCaveat.
const editsSavedPrefix = "Working-tree edits saved (staged or not) up to "

// editsCheckedCaveat states what a checked index covers. The commit comparison
// above still holds; what changes is that working-tree edits up to the check
// are in the index.
func editsCheckedCaveat(p *Provenance, at time.Time) string {
	// Said on every answer, so it is kept to what the reader acts on: which
	// edits are in, as of when, and which never are. (215 bytes before, 130 now.)
	s := editsSavedPrefix + at.UTC().Format(time.RFC3339) +
		" are in this answer"
	if n := len(p.RefreshedFiles) + p.RefreshedMore; n > 0 {
		noun := "files"
		if n == 1 {
			noun = "file"
		}
		s += fmt.Sprintf("; %d %s changed since the previous check %s re-indexed first", n, noun, verbBe(n))
	}
	return s + "; later saves and unsaved editor buffers are not."
}

func verbBe(n int) string {
	if n == 1 {
		return "was"
	}
	return "were"
}
