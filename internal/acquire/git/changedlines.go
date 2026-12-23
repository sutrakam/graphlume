package git

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

// LineSpan is a run of lines, 1-based and inclusive at both ends.
type LineSpan struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Overlaps reports whether the span shares a line with [start, end].
func (s LineSpan) Overlaps(start, end int) bool {
	if end < start {
		end = start
	}
	return s.Start <= end && start <= s.End
}

// LineChanges is which lines a diff touches, by path on each side. Paths are
// relative to the repository root, as ChangedSince's are. A file the diff
// touches without a hunk (binary, a mode change, a quoted name this parser
// does not decode) is absent from both maps, so a caller that narrows by line
// must treat an absent file as changed throughout.
type LineChanges struct {
	// Old holds the base-side lines a hunk replaced or removed, keyed by the
	// base path. A pure insertion is the pair of lines it lands between.
	Old map[string][]LineSpan
	// New holds the head-side lines a hunk wrote, keyed by the head path. A
	// pure deletion is the pair of lines either side of the gap it left.
	New map[string][]LineSpan
}

// ChangedLines reports the lines that differ between two revisions, read
// from `git diff --unified=0 -M` with every program the repository could
// configure (external diff, textconv, hooks) turned off.
//
// from == "" is the empty tree, so every file is added and every line is
// changed: nothing narrows, and the result is empty. to == "" is HEAD.
func (r *Repo) ChangedLines(ctx context.Context, from, to string) (LineChanges, error) {
	out := LineChanges{Old: map[string][]LineSpan{}, New: map[string][]LineSpan{}}
	if !r.isRepo || from == "" {
		return out, nil
	}
	if to == "" {
		to = "HEAD"
	}
	if strings.HasPrefix(from, "-") {
		return out, errBadRevision(from)
	}
	if strings.HasPrefix(to, "-") {
		return out, errBadRevision(to)
	}
	raw, err := readOnlyGit(ctx, r.root, "-c", "core.quotePath=false", "diff", "--unified=0", "-M",
		"--no-color", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", from, to, "--")
	if err != nil {
		return out, err
	}
	parseChangedLines(raw, out)
	return out, nil
}

// parseChangedLines fills out from a --unified=0 patch.
func parseChangedLines(raw []byte, out LineChanges) {
	var oldPath, newPath string
	for _, line := range strings.Split(string(raw), "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			oldPath, newPath = "", ""
		case strings.HasPrefix(line, "--- "):
			oldPath = patchPath(strings.TrimPrefix(line, "--- "), "a/")
		case strings.HasPrefix(line, "+++ "):
			newPath = patchPath(strings.TrimPrefix(line, "+++ "), "b/")
		case strings.HasPrefix(line, "@@ "):
			os, oc, ns, nc, ok := hunkHeader(line)
			if !ok {
				continue
			}
			if oldPath != "" {
				out.Old[oldPath] = append(out.Old[oldPath], hunkSpan(os, oc))
			}
			if newPath != "" {
				out.New[newPath] = append(out.New[newPath], hunkSpan(ns, nc))
			}
		}
	}
}

// patchPath is the path a ---/+++ line names, or "" for /dev/null and for a
// quoted name (one with a character git escapes), which is left undecoded.
func patchPath(p, prefix string) string {
	if i := strings.IndexByte(p, '\t'); i >= 0 {
		p = p[:i]
	}
	if p == "/dev/null" || strings.HasPrefix(p, `"`) {
		return ""
	}
	return strings.TrimPrefix(p, prefix)
}

// hunkSpan is the lines one side of a hunk covers. A count of zero is a gap
// after line start, so the span is the two lines either side of it.
func hunkSpan(start, count int) LineSpan {
	if count == 0 {
		return LineSpan{Start: max(start, 1), End: start + 1}
	}
	return LineSpan{Start: start, End: start + count - 1}
}

// hunkHeader reads "@@ -a,b +c,d @@" (a count left out is 1).
func hunkHeader(line string) (oldStart, oldCount, newStart, newCount int, ok bool) {
	f := strings.Fields(line)
	if len(f) < 3 || !strings.HasPrefix(f[1], "-") || !strings.HasPrefix(f[2], "+") {
		return 0, 0, 0, 0, false
	}
	side := func(s string) (int, int, bool) {
		a, b, has := strings.Cut(s, ",")
		start, err := strconv.Atoi(a)
		if err != nil {
			return 0, 0, false
		}
		n := 1
		if has {
			if n, err = strconv.Atoi(b); err != nil {
				return 0, 0, false
			}
		}
		return start, n, true
	}
	os, oc, ok1 := side(f[1][1:])
	ns, nc, ok2 := side(f[2][1:])
	return os, oc, ns, nc, ok1 && ok2
}

// ContentHashesAt is, for each path (relative to the repository root) that
// rev holds, the content hashes the index could have recorded for it: the
// SHA-256 of the bytes as stored and, for a text file, of the same bytes with
// CRLF line ends (a core.autocrlf checkout). A caller compares an indexed
// file's hash with these to know whether the index read the file as committed.
func (r *Repo) ContentHashesAt(ctx context.Context, rev string, paths []string) (map[string][]string, error) {
	if !r.isRepo {
		return map[string][]string{}, nil
	}
	blobs, err := BlobsAt(ctx, r.root, rev, paths)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]string, len(blobs))
	for p, b := range blobs {
		out[p] = blobHashCandidates(b)
	}
	return out, nil
}

func blobHashCandidates(blob []byte) []string {
	sum := func(b []byte) string {
		s := sha256.Sum256(b)
		return hex.EncodeToString(s[:])
	}
	out := []string{sum(blob)}
	if bytes.IndexByte(blob, '\n') >= 0 {
		crlf := bytes.ReplaceAll(bytes.ReplaceAll(blob, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
		if h := sum(crlf); h != out[0] {
			out = append(out, h)
		}
	}
	return out
}
