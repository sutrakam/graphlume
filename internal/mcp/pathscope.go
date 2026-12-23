package mcp

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/capability/redirect"
	"github.com/sutrakam/graphlume/internal/capability/tests"
	"github.com/sutrakam/graphlume/internal/capability/tracelookup"
	"github.com/sutrakam/graphlume/internal/globmatch"
)

// A shared server's token can be narrowed to some paths of a repository
// (Deps.PathScope). The query runs as for anyone; what it found outside those
// paths is then taken out of the answer in respond, before the answer is
// counted, bounded or graded, so neither the rows nor the numbers describe
// files the token may not read.
//
// The tool's own summary is replaced when anything was taken out: tools
// write counts into it ("Found 5 ..."), and a count of rows the caller does
// not receive tells it they exist. Text a tool wrote (summary, notes, causes,
// the why of a row) is read for file paths too, whether or not a row was
// dropped: one that names a file outside the paths is withheld or replaced.
// The check is by shape (textInScope), so it errs toward withholding.

// wholeRepositoryTool reports whether the tool named builds its answer in its
// own frame (indexState.result) rather than through respond: structure, its
// rollup and the reports. narrowToPaths never sees those answers, and their
// counts, ranks and file names cover the whole repository, so a server
// narrowed to paths does not offer them at all.
func wholeRepositoryTool(name string) bool {
	return name == "structure" || slices.Contains(reportTools(), name)
}

// inPathScope reports whether the repository-relative path p is one the
// globs allow. An empty p is not a file and is kept.
func inPathScope(globs []string, p string) bool {
	if len(globs) == 0 || p == "" {
		return true
	}
	p = strings.ReplaceAll(p, "\\", "/")
	cleaned := path.Clean(p)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return false
	}
	p = strings.TrimPrefix(cleaned, "./")
	for _, g := range globs {
		if globmatch.Path(g, p) {
			return true
		}
	}
	return false
}

// narrowToPaths drops every row of r about a file outside globs and
// recomputes what counted them. No globs, no change.
//
// A page paginate built was filtered before it was counted, so its total is
// exact. Any other page was counted in the store over the whole repository:
// rows past this page may be outside the paths too, so no total can be
// recomputed and none is given (Page.TotalWithheld), whether or not this
// page lost a row, so that the answer does not differ by what is hidden.
func (r *Response) narrowToPaths(globs []string) {
	if len(globs) == 0 {
		return
	}
	dropped := 0
	p := r.Page
	withhold := p != nil && !p.scopeExact
	if p != nil && p.scopeExact {
		dropped += p.scopeDropped
	}

	var rawIdx []int
	rawLen := len(r.Items)
	items := r.Items[:0]
	for i, it := range r.Items {
		if inPathScope(globs, it.Path) {
			items = append(items, it)
			rawIdx = append(rawIdx, i)
		} else {
			dropped++
		}
	}
	clear(r.Items[len(items):])
	r.Items = items

	if col := pathColumn(r.Columns); col >= 0 {
		rows := r.Rows[:0]
		for _, row := range r.Rows {
			if p, ok := cellString(row, col); ok && !inPathScope(globs, p) {
				dropped++
				continue
			}
			rows = append(rows, row)
		}
		clear(r.Rows[len(rows):])
		r.Rows = rows
	}

	r.LexicalCandidates = keepIn(globs, r.LexicalCandidates, func(c LexicalCandidate) string { return c.Path })
	r.ProofPending = keepIn(globs, r.ProofPending, func(p string) string { return p })
	dropped += r.narrowRenamePlan(globs) + r.narrowTestPlan(globs)
	dropped += r.narrowRedirects(globs) + r.narrowStackTrace(globs)
	r.narrowBlocks(globs)
	r.narrowText(globs)

	if withhold && !p.TotalWithheld {
		p.TotalWithheld = true
		p.rawIdx, p.rawLen, p.rawTotal = rawIdx, rawLen, p.Total
		p.Total = 0
	}
	summaryLeaks := !textInScope(globs, r.Summary)
	if dropped == 0 && !withhold && !summaryLeaks {
		return
	}
	n := len(r.Items) + len(r.Rows)
	if dropped == 0 && !withhold {
		// Nothing the counts were taken over is gone; only the words name a
		// file the caller may not read.
		r.Summary = fmt.Sprintf("%d result(s) in the paths this token may read.", n)
		return
	}
	// Counted over rows the caller no longer receives; there is no honest
	// number to put in their place.
	r.CallerCounts = nil
	if withhold {
		r.Summary = fmt.Sprintf("%d result(s) on this page in the paths this token may read.", n)
		return
	}
	r.Summary = fmt.Sprintf("%d result(s) in the paths this token may read.", n)
}

// narrowRenamePlan drops the plan's sites outside globs and returns how many.
// The plan token applies every Apply site and the definition, so it is
// withdrawn when any of them was outside: it would edit what the caller may
// not read.
func (r *Response) narrowRenamePlan(globs []string) int {
	rp := r.RenamePlan
	if rp == nil {
		return 0
	}
	before := len(rp.Apply) + len(rp.Review) + len(rp.Skipped)
	apply := len(rp.Apply)
	review := len(rp.Review)
	rp.Apply = keepIn(globs, rp.Apply, renameEditPath)
	rp.Review = keepIn(globs, rp.Review, renameEditPath)
	rp.Skipped = keepIn(globs, rp.Skipped, renameEditPath)
	dropped := before - len(rp.Apply) - len(rp.Review) - len(rp.Skipped)
	if rp.Definition != nil && !inPathScope(globs, rp.Definition.Path) {
		rp.Definition = nil
		dropped++
		rp.PlanToken = ""
	}
	if len(rp.Apply) != apply || len(rp.Review) != review {
		rp.PlanToken = ""
	}
	if rp.PlanToken == "" && len(r.Notes) > 0 {
		notes := r.Notes[:0]
		for _, n := range r.Notes {
			if !strings.Contains(n, "plan_token=") {
				notes = append(notes, n)
			}
		}
		clear(r.Notes[len(notes):])
		r.Notes = notes
	}
	return dropped
}

func renameEditPath(e RenameEdit) string { return e.Path }

// narrowTestPlan drops each command that runs a test file outside globs, and
// each unplanned test in one, and returns how many. A command is not split:
// its test names and its command line are not per file.
func (r *Response) narrowTestPlan(globs []string) int {
	tp := r.TestPlan
	if tp == nil {
		return 0
	}
	before := len(tp.Commands) + len(tp.Unplanned)
	cmds := tp.Commands[:0]
	for _, c := range tp.Commands {
		if len(keepIn(globs, append([]string(nil), c.Files...), func(p string) string { return p })) == len(c.Files) {
			cmds = append(cmds, c)
		}
	}
	tp.Commands = cmds
	tp.Unplanned = keepIn(globs, tp.Unplanned, func(u tests.Unplanned) string { return u.File })
	return before - len(tp.Commands) - len(tp.Unplanned)
}

// keepIn filters xs in place to those whose path is inside globs.
func keepIn[T any](globs []string, xs []T, path func(T) string) []T {
	if xs == nil {
		return nil
	}
	out := xs[:0]
	for _, x := range xs {
		if inPathScope(globs, path(x)) {
			out = append(out, x)
		}
	}
	clear(xs[len(out):])
	return out
}

// pathColumn is the index of a table's file column, or -1.
func pathColumn(cols []string) int {
	for i, c := range cols {
		switch strings.ToLower(c) {
		case "path", "file":
			return i
		}
	}
	return -1
}

func cellString(row []any, i int) (string, bool) {
	if i >= len(row) {
		return "", false
	}
	s, ok := row[i].(string)
	return s, ok
}

// withheldNote stands for the notes taken out of an answer. It carries no
// count and no name, so it says nothing about what was outside.
const withheldNote = "Some notes were withheld: they name files outside the paths this token may read."

// narrowText withholds the tool-written text that names a file outside globs.
func (r *Response) narrowText(globs []string) {
	n := len(r.Notes)
	r.Notes = keepTextIn(globs, r.Notes)
	if len(r.Notes) != n {
		r.Notes = append(r.Notes, withheldNote)
	}
	r.Causes = keepTextIn(globs, r.Causes)
	for i := range r.Items {
		if !textInScope(globs, r.Items[i].Why) {
			r.Items[i].Why = ""
		}
	}
	if f := r.Flow; f != nil {
		f.Gaps = keepTextIn(globs, f.Gaps)
	}
	if v := r.Verdict; v != nil {
		v.Signals = keepTextIn(globs, v.Signals)
		if !textInScope(globs, v.NextStep) {
			v.NextStep = ""
		}
	}
}

// narrowBlocks narrows the blocks of an answer that list files beside its
// rows: stable_context, the boundary report, the handoff capsule and the
// worktree and escalation advisories.
func (r *Response) narrowBlocks(globs []string) {
	r.Stable = stableInScope(globs, r.Stable)
	if b := r.Boundary; b != nil {
		sites := b.Sites[:0]
		followed := 0
		for _, st := range b.Sites {
			if !inPathScope(globs, st.Path) || !textInScope(globs, st.In) {
				continue
			}
			st.Candidates = keepTextIn(globs, st.Candidates)
			// Counted over every definition of the name, wherever it is.
			st.CandidateCount = len(st.Candidates)
			followed += st.CandidateCount
			sites = append(sites, st)
		}
		clear(b.Sites[len(sites):])
		b.Sites, b.NotFollowed = sites, followed
		if len(b.Sites) == 0 {
			r.Boundary = nil
		}
	}
	if h := r.Handoff; h != nil {
		h.ChangedFiles = keepIn(globs, h.ChangedFiles, func(p string) string { return p })
		h.UnindexedChanges = keepTextIn(globs, h.UnindexedChanges)
		h.RecommendedTests = keepTextIn(globs, h.RecommendedTests)
		h.Unresolved = keepTextIn(globs, h.Unresolved)
		h.Caveats = keepTextIn(globs, h.Caveats)
		h.ChangedSymbols = keepIn(globs, h.ChangedSymbols, func(s HandoffSymbol) string { return s.File })
		callerIn := func(c HandoffCaller) bool { return inPathScope(globs, c.File) && textInScope(globs, c.Of) }
		h.ExactCallers = keepIf(h.ExactCallers, callerIn)
		h.InferredCallers = keepIf(h.InferredCallers, callerIn)
		// Counted before the scope; the lists are what is left.
		h.TruncatedCounts = nil
		h.Stable = stableInScope(globs, h.Stable)
	}
	if sw := r.SiblingWorktrees; sw != nil {
		sw.Overlaps = keepIn(globs, sw.Overlaps, func(o acquiregit.SiblingOverlap) string { return o.File })
		if len(sw.Overlaps) == 0 && sw.Skipped == "" {
			r.SiblingWorktrees = nil
		}
	}
	if e := r.Escalation; e != nil {
		for i := range e.Triggers {
			tr := &e.Triggers[i]
			tr.Files = keepIn(globs, tr.Files, func(p string) string { return p })
			if !textInScope(globs, tr.Reason) {
				tr.Reason = "names files outside the paths this token may read"
			}
		}
	}
}

// stableInScope is sc, or nil when it names a file outside globs. The server
// builds it from the scoped files (doNotRead, hotspotAdvisories), so this is
// the backstop: its text is laid out and hashed, and is not cut line by line.
func stableInScope(globs []string, sc *StableContext) *StableContext {
	if sc == nil {
		return nil
	}
	if len(keepTextIn(globs, append([]string(nil), sc.DoNotRead...))) != len(sc.DoNotRead) ||
		len(keepTextIn(globs, append([]string(nil), sc.Hotspots...))) != len(sc.Hotspots) {
		return nil
	}
	return sc
}

// narrowRedirects drops each redirect from, to or through a file outside
// globs, and returns how many.
func (r *Response) narrowRedirects(globs []string) int {
	before := len(r.Redirects)
	r.Redirects = keepIf(r.Redirects, func(rd redirect.Redirect) bool {
		return inPathScope(globs, rd.From) && inPathScope(globs, rd.To) && inPathScope(globs, rd.Source)
	})
	for i := range r.Redirects {
		rd := &r.Redirects[i]
		rd.Candidates = keepTextIn(globs, rd.Candidates)
		rd.CandidateCount = min(rd.CandidateCount, len(rd.Candidates))
	}
	return before - len(r.Redirects)
}

// narrowStackTrace unties every frame the index tied to a file outside globs
// and returns how many. The frame stays, as the caller sent it; what the
// index said about it goes, and it counts as unmatched. An ambiguous frame
// that lost a candidate is untied too: what is left is not the index's
// answer. The primary frame is dropped when it was untied.
func (r *Response) narrowStackTrace(globs []string) int {
	rep := r.StackTrace
	if rep == nil {
		return 0
	}
	untied := 0
	for si := range rep.Sections {
		for fi := range rep.Sections[si].Frames {
			if narrowFrame(globs, &rep.Sections[si].Frames[fi]) {
				untied++
			}
		}
	}
	if p := rep.Primary; p != nil && narrowFrame(globs, p) {
		rep.Primary = nil
	}
	rep.Owned, rep.Ambiguous, rep.External, rep.Unmatched = 0, 0, 0, 0
	for _, sec := range rep.Sections {
		for _, f := range sec.Frames {
			switch f.Status {
			case tracelookup.StatusOwned:
				rep.Owned++
			case tracelookup.StatusAmbiguous:
				rep.Ambiguous++
			case tracelookup.StatusExternal:
				rep.External++
			default:
				rep.Unmatched++
			}
		}
	}
	rep.Notes = keepTextIn(globs, rep.Notes)
	return untied
}

// narrowFrame narrows one frame and reports whether it was untied.
func narrowFrame(globs []string, f *tracelookup.Frame) bool {
	f.Tests = keepIn(globs, f.Tests, func(t tracelookup.Test) string { return t.Path })
	if !textInScope(globs, f.TestsNote) {
		f.TestsNote = ""
	}
	cands := len(f.Candidates)
	if inPathScope(globs, f.Path) && len(keepTextIn(globs, append([]string(nil), f.Candidates...))) == cands {
		if !textInScope(globs, f.Why) {
			f.Why = "outside the paths this token may read"
		}
		return false
	}
	*f = tracelookup.Frame{
		Frame: f.Frame, Section: f.Section, Position: f.Position,
		Status: tracelookup.StatusUnmatched,
		Why:    "tied to no file in the paths this token may read",
	}
	return true
}

// keepIf filters xs in place to those keep accepts.
func keepIf[T any](xs []T, keep func(T) bool) []T {
	if xs == nil {
		return nil
	}
	out := xs[:0]
	for _, x := range xs {
		if keep(x) {
			out = append(out, x)
		}
	}
	clear(xs[len(out):])
	return out
}

// keepTextIn filters xs in place to the texts that name no file outside globs.
func keepTextIn(globs []string, xs []string) []string {
	return keepIf(xs, func(s string) bool { return textInScope(globs, s) })
}

// pathToken is a run of the characters a repository path is written in.
var pathToken = regexp.MustCompile(`[A-Za-z0-9_@~+\-./]+`)

// pathExt is a file extension as tools print them: lower case, short, not a
// number. "graph.Query" and "2.5" are not files; "main.go" is.
var pathExt = regexp.MustCompile(`^[a-z][a-z0-9]{0,5}$`)

// textInScope reports whether s names no file outside globs. A word is read
// as a file when it has a slash, or ends in an extension; a ":line" after it
// is not part of it. It errs toward reading words as files, so a note that
// only looks like it names one outside is withheld too.
func textInScope(globs []string, s string) bool {
	if len(globs) == 0 || s == "" {
		return true
	}
	for _, tok := range pathToken.FindAllString(s, -1) {
		tok = strings.TrimRight(tok, ".")
		if tok == "" {
			continue
		}
		isPath := strings.Contains(tok, "/")
		if !isPath {
			if i := strings.LastIndexByte(tok, '.'); i > 0 && pathExt.MatchString(tok[i+1:]) {
				isPath = true
			}
		}
		if isPath && !inPathScope(globs, tok) {
			return false
		}
	}
	return true
}
