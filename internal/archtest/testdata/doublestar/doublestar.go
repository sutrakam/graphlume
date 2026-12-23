// Package doublestar plants recursive "**" matchers.
package doublestar

import "path"

const spanAll = "**"

// recursiveMatch tries every split of segs for each "**": exponential.
func recursiveMatch(glob, segs []string) bool { // want
	for len(glob) > 0 {
		if glob[0] == "**" {
			for i := 0; i <= len(segs); i++ {
				if recursiveMatch(glob[1:], segs[i:]) {
					return true
				}
			}
			return false
		}
		if len(segs) == 0 {
			return false
		}
		if ok, _ := path.Match(glob[0], segs[0]); !ok {
			return false
		}
		glob, segs = glob[1:], segs[1:]
	}
	return len(segs) == 0
}

type matcher struct{}

func (m matcher) match(glob, segs []string) bool { // want
	if len(glob) == 0 {
		return len(segs) == 0
	}
	if spanAll != glob[0] {
		return len(segs) > 0 && glob[0] == segs[0] && m.match(glob[1:], segs[1:])
	}
	return m.match(glob[1:], segs) || (len(segs) > 0 && m.match(glob, segs[1:]))
}

func closureMatch(glob, segs []string) bool {
	var rec func(g, s []string) bool
	rec = func(g, s []string) bool { // want
		if len(g) == 0 {
			return len(s) == 0
		}
		switch g[0] {
		case "**":
			return rec(g[1:], s) || (len(s) > 0 && rec(g, s[1:]))
		default:
			return len(s) > 0 && g[0] == s[0] && rec(g[1:], s[1:])
		}
	}
	return rec(glob, segs)
}

// collapse compares with "**" but does not recurse: clean.
func collapse(glob []string) []string {
	var out []string
	for _, g := range glob {
		if g == "**" && len(out) > 0 && out[len(out)-1] == "**" {
			continue
		}
		out = append(out, g)
	}
	return out
}

// depth recurses but has nothing to do with "**": clean.
func depth(segs []string) int {
	if len(segs) == 0 {
		return 0
	}
	return 1 + depth(segs[1:])
}

var _ = []interface{}{recursiveMatch, matcher{}.match, closureMatch, collapse, depth}
