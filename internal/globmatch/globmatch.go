// Package globmatch is GraphLume's one matcher for '/'-separated globs in
// which a whole "**" segment spans zero or more path segments.
//
// Ignore files, architecture rules and workspace manifests all hold such
// globs, and all of them are repository content: a committed file chooses
// the pattern. A matcher that tries every way to share the path between the
// "**" segments costs time exponential in their number, so forty of them in
// a pnpm-workspace.yaml would hang an index. Match is instead a dynamic
// program over (pattern segment, path segment) that never backtracks: its
// cost is the product of the two lengths, and adjacent "**" segments, which
// describe the same set as one, cost no more than one.
//
// How a single segment matches is the caller's: ignore rules use
// path.Match with git's literal fallback, architecture rules their own
// iterative wildcard, workspace manifests path.Match (see Path). Only the
// spanning of "**" lives here, and an archtest keeps any other package
// from growing its own recursive version.
package globmatch

import (
	"path"
	"strings"
)

// DoubleStar is the segment that spans zero or more path segments.
const DoubleStar = "**"

// stackSegments is the path length whose two DP rows live on the stack; a
// longer path allocates them.
const stackSegments = 128

// Match reports whether pats matches parts. A pattern segment for which
// doubleStar is true spans zero or more path segments; every other one must
// match exactly one path segment, as one decides. An empty pattern matches
// only an empty path.
func Match[S any](pats []S, parts []string, doubleStar func(S) bool, one func(S, string) bool) bool {
	n, m := len(pats), len(parts)
	stars, last := 0, -1
	for i := range pats {
		if doubleStar(pats[i]) {
			stars++
			last = i
		}
	}

	switch {
	case stars == 0:
		// Fixed arity: a length mismatch decides, and there is nothing to
		// search.
		if n != m {
			return false
		}
		for i, part := range parts {
			if !one(pats[i], part) {
				return false
			}
		}
		return true
	case stars == 1 && last == 0:
		// A leading "**" before fixed-arity segments: only one alignment
		// is possible, the tail against the path's last segments.
		tail := pats[1:]
		if m < len(tail) {
			return false
		}
		off := m - len(tail)
		for i := range tail {
			if !one(tail[i], parts[off+i]) {
				return false
			}
		}
		return true
	}

	// next[j] reports whether pats[i+1:] matches parts[j:]; cur[j] is the
	// same for pats[i:].
	var nextBuf, curBuf [stackSegments + 1]bool
	var next, cur []bool
	if m <= stackSegments {
		next, cur = nextBuf[:m+1], curBuf[:m+1]
	} else {
		next, cur = make([]bool, m+1), make([]bool, m+1)
	}
	next[m] = true // an exhausted pattern matches an exhausted path
	for i := n - 1; i >= 0; i-- {
		if doubleStar(pats[i]) {
			if i+1 < n && doubleStar(pats[i+1]) {
				// "**/**" is "**": this row would equal the one below.
				continue
			}
			// Either "**" stops here, or it swallows parts[j] and carries
			// on.
			cur[m] = next[m]
			for j := m - 1; j >= 0; j-- {
				cur[j] = next[j] || cur[j+1]
			}
		} else {
			// A concrete segment consumes exactly one path segment, so it
			// cannot match where the path has run out.
			cur[m] = false
			for j := m - 1; j >= 0; j-- {
				cur[j] = next[j+1] && one(pats[i], parts[j])
			}
		}
		cur, next = next, cur
	}
	return next[0]
}

// Split splits a glob or a path into its segments, dropping empty and "."
// segments (so "./a//b" is "a/b") and collapsing runs of "**" into one.
func Split(s string) []string {
	var out []string
	for _, seg := range strings.Split(s, "/") {
		switch {
		case seg == "" || seg == ".":
		case seg == DoubleStar && len(out) > 0 && out[len(out)-1] == DoubleStar:
		default:
			out = append(out, seg)
		}
	}
	return out
}

// Path reports whether the slash-separated path p matches the glob pattern,
// where "**" spans zero or more segments and every other segment uses
// path.Match's syntax. A segment path.Match cannot parse matches nothing.
func Path(pattern, p string) bool {
	return Match(Split(pattern), Split(p), isDoubleStar, pathSegment)
}

func isDoubleStar(s string) bool { return s == DoubleStar }

func pathSegment(pat, name string) bool {
	ok, err := path.Match(pat, name)
	return err == nil && ok
}
