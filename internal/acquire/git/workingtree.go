package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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

// BlobsAt reads each path's content as committed at rev, with one
// `git cat-file --batch` and no filter or textconv (the bytes git stores). A
// path rev does not hold, or one whose name holds a newline (which the batch
// protocol cannot carry), is left out of the map.
func BlobsAt(ctx context.Context, root, rev string, paths []string) (map[string][]byte, error) {
	if strings.HasPrefix(rev, "-") {
		return nil, errBadRevision(rev)
	}
	var in bytes.Buffer
	var asked []string
	for _, p := range paths {
		if p == "" || strings.ContainsAny(p, "\n\r") {
			continue
		}
		in.WriteString(rev + ":" + p + "\n")
		asked = append(asked, p)
	}
	out := make(map[string][]byte, len(asked))
	if len(asked) == 0 {
		return out, nil
	}
	raw, err := readOnlyGitInput(ctx, root, &in, "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	return parseCatFileBatch(raw, asked)
}

// parseCatFileBatch splits `git cat-file --batch` output, one record per
// asked path in order: "<oid> <type> <size>\n<content>\n", or
// "<name> missing\n" (or "ambiguous") for a name with no object.
func parseCatFileBatch(raw []byte, asked []string) (map[string][]byte, error) {
	out := make(map[string][]byte, len(asked))
	for _, p := range asked {
		nl := bytes.IndexByte(raw, '\n')
		if nl < 0 {
			return nil, errors.New("git cat-file: output ended early")
		}
		header := strings.Fields(string(raw[:nl]))
		raw = raw[nl+1:]
		if len(header) != 3 {
			continue // missing or ambiguous: no content follows
		}
		size, err := strconv.Atoi(header[2])
		if err != nil || size < 0 || size+1 > len(raw) {
			return nil, fmt.Errorf("git cat-file: bad record header %q", strings.Join(header, " "))
		}
		if header[1] == "blob" {
			out[p] = raw[:size:size]
		}
		raw = raw[size+1:]
	}
	return out, nil
}

// errBadRevision refuses a revision git would read as an option.
type errBadRevision string

func (e errBadRevision) Error() string {
	return "git: revision " + strconv.Quote(string(e)) + " may not start with '-'"
}
