package extractver

import (
	"cmp"
	"strconv"
	"strings"
)

// NewerBuild reports whether the build named recorded is a later release than
// the one named running, by semantic versioning's order. A build with no
// release number ("dev", or an index that records none) is before every
// release, and two of them are never one before the other.
//
// It is asked by a process about to redo what the build before it did to an
// index. Two builds can hold one index at once: a long-running server started
// before an upgrade, and the commands and watchers started after it. If each
// redid the other's work neither would ever finish, so only the later one may.
func NewerBuild(recorded, running string) bool {
	r, ok := parseRelease(recorded)
	if !ok {
		return false
	}
	n, ok := parseRelease(running)
	return !ok || r.compare(n) > 0
}

// release is a semantic version without its build metadata.
type release struct {
	num [3]uint64
	pre []string
}

func parseRelease(s string) (release, bool) {
	var r release
	s, _, _ = strings.Cut(strings.TrimPrefix(s, "v"), "+")
	core, pre, hasPre := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	if len(parts) != len(r.num) {
		return r, false
	}
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return r, false
		}
		r.num[i] = n
	}
	if hasPre {
		r.pre = strings.Split(pre, ".")
	}
	return r, true
}

func (r release) compare(o release) int {
	for i := range r.num {
		if c := cmp.Compare(r.num[i], o.num[i]); c != 0 {
			return c
		}
	}
	// A release is after its own pre-releases.
	switch {
	case len(r.pre) == 0 || len(o.pre) == 0:
		return cmp.Compare(len(o.pre), len(r.pre))
	}
	for i := range min(len(r.pre), len(o.pre)) {
		a, aErr := strconv.ParseUint(r.pre[i], 10, 64)
		b, bErr := strconv.ParseUint(o.pre[i], 10, 64)
		c := 0
		switch {
		case aErr == nil && bErr == nil:
			c = cmp.Compare(a, b)
		case aErr == nil:
			c = -1 // a number is before a word
		case bErr == nil:
			c = 1
		default:
			c = strings.Compare(r.pre[i], o.pre[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(r.pre), len(o.pre))
}
