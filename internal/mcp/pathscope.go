package mcp

import (
	"fmt"
	"strings"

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
func (r *Response) narrowToPaths(globs []string) {
	if len(globs) == 0 {
		return
	}
	dropped := 0

	items := r.Items[:0]
	for _, it := range r.Items {
		if inPathScope(globs, it.Path) {
			items = append(items, it)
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

	lex := r.LexicalCandidates[:0]
	for _, c := range r.LexicalCandidates {
		if inPathScope(globs, c.Path) {
			lex = append(lex, c)
		}
	}
	r.LexicalCandidates = lex

	pending := r.ProofPending[:0]
	for _, p := range r.ProofPending {
		if inPathScope(globs, p) {
			pending = append(pending, p)
		}
	}
	r.ProofPending = pending

	if dropped == 0 {
		return
	}
	if p := r.Page; p != nil {
		p.Total = max(p.Offset+len(r.Items), p.Total-dropped)
	}
	// Counted over rows the caller no longer receives; there is no honest
	// number to put in their place.
	r.CallerCounts = nil
	n := len(r.Items) + len(r.Rows)
	r.Summary = fmt.Sprintf("%d result(s) in the paths this token may read.", n)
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
