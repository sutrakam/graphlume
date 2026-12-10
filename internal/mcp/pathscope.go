package mcp

import (
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/tests"
	"github.com/satyendrakumarsingh/graphlume/internal/globmatch"
)

// A shared server's token can be narrowed to some paths of a repository
// (Deps.PathScope). The query runs as for anyone; what it found outside those
// paths is then taken out of the answer in respond, before the answer is
// counted, bounded or graded, so neither the rows nor the numbers describe
// files the token may not read.
//
// The tool's own summary is replaced when anything was taken out: tools
// write counts into it ("Found 5 ..."), and a count of rows the caller does
// not receive tells it they exist.

// inPathScope reports whether the repository-relative path p is one the
// globs allow. An empty p is not a file and is kept.
func inPathScope(globs []string, p string) bool {
	if len(globs) == 0 || p == "" {
		return true
	}
	p = strings.TrimPrefix(p, "./")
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

	if withhold && !p.TotalWithheld {
		p.TotalWithheld = true
		p.rawIdx, p.rawLen, p.rawTotal = rawIdx, rawLen, p.Total
		p.Total = 0
	}
	if dropped == 0 && !withhold {
		return
	}
	// Counted over rows the caller no longer receives; there is no honest
	// number to put in their place.
	r.CallerCounts = nil
	n := len(r.Items) + len(r.Rows)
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
	rp.Apply = keepIn(globs, rp.Apply, renameEditPath)
	rp.Review = keepIn(globs, rp.Review, renameEditPath)
	rp.Skipped = keepIn(globs, rp.Skipped, renameEditPath)
	dropped := before - len(rp.Apply) - len(rp.Review) - len(rp.Skipped)
	if rp.Definition != nil && !inPathScope(globs, rp.Definition.Path) {
		rp.Definition = nil
		dropped++
		rp.PlanToken = ""
	}
	if len(rp.Apply) != apply {
		rp.PlanToken = ""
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
