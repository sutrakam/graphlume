package git

import (
	"bytes"
	"context"
	"strconv"
	"strings"
)

// The working tree as git itself reports it, for prompt grounding and the
// session handoff. Read with the git binary under the same hardening as
// gitReadOnly (no fsmonitor hook, no external diff driver, no textconv
// filter), because go-git has no hunk-level diff and its status rehashes
// every file whose stat data changed, which a 150 ms grounding budget cannot
// pay on a large checkout.

// StatusEntry is one path `git status` reports.
type StatusEntry struct {
	// X and Y are the index and working-tree status codes ('M', 'A', 'D',
	// 'R', 'C', 'U', '?', '!', ' ').
	X, Y byte
	// Path is the path as it is now; for a rename or copy, the new path.
	Path string
	// OrigPath is, for a rename or copy, the path it came from.
	OrigPath string
}

// Untracked reports a file git does not know about.
func (e StatusEntry) Untracked() bool { return e.X == '?' && e.Y == '?' }

// Deleted reports a tracked file removed from the index or the working tree.
func (e StatusEntry) Deleted() bool { return e.X == 'D' || e.Y == 'D' }

// ParsePorcelainZ parses `git status --porcelain=v1 -z`.
//
// Records are NUL-terminated, "XY PATH", and a rename or copy is followed by
// one more NUL-terminated field, the path it came from. -z is what keeps the
// first record whole: trimming newline-separated output before slicing each
// line at [3:] turns " M foo.go" into "M foo.go" and then "oo.go". It also
// keeps paths with spaces, quotes and newlines intact, which the quoted
// newline format does not.
func ParsePorcelainZ(out []byte) []StatusEntry {
	var entries []StatusEntry
	fields := bytes.Split(out, []byte{0})
	for i := 0; i < len(fields); i++ {
		rec := fields[i]
		if len(rec) < 4 || rec[2] != ' ' {
			continue
		}
		e := StatusEntry{X: rec[0], Y: rec[1], Path: normPath(string(rec[3:]))}
		if (e.X == 'R' || e.X == 'C' || e.Y == 'R' || e.Y == 'C') && i+1 < len(fields) {
			i++
			e.OrigPath = normPath(string(fields[i]))
		}
		if e.Path != "" {
			entries = append(entries, e)
		}
	}
	return entries
}

// WorkingTreeStatus runs `git status --porcelain=v1 -z` in root and returns
// the parsed entries and the raw output (stable for a given tree state, so
// usable as a fingerprint).
func WorkingTreeStatus(ctx context.Context, root string) ([]StatusEntry, []byte, error) {
	out, err := readOnlyGit(ctx, root, "status", "--porcelain=v1", "-z", "--untracked-files=normal")
	if err != nil {
		return nil, nil, err
	}
	return ParsePorcelainZ(out), out, nil
}

// WorkingTreeDiff runs `git diff --unified=0 -M <base>` in root: the working
// tree against base, with renames detected, zero context lines, and no
// external diff driver or textconv filter.
func WorkingTreeDiff(ctx context.Context, root, base string) ([]byte, error) {
	if strings.HasPrefix(base, "-") {
		return nil, errBadRevision(base)
	}
	return readOnlyGit(ctx, root, "diff", "--unified=0", "-M", "--no-color", "--no-ext-diff", "--no-textconv", base, "--")
}

// RevParse resolves rev to a full commit id in root.
func RevParse(ctx context.Context, root, rev string) (string, error) {
	if strings.HasPrefix(rev, "-") {
		return "", errBadRevision(rev)
	}
	out, err := readOnlyGit(ctx, root, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// errBadRevision refuses a revision git would read as an option.
type errBadRevision string

func (e errBadRevision) Error() string {
	return "git: revision " + strconv.Quote(string(e)) + " may not start with '-'"
}
