package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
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

// The project root may be a subdirectory of its repository (a monorepo
// service). git prints status paths relative to the repository top, while
// the index stores paths relative to the project root, so every path these
// functions return is relative to root, and only changes under root are
// reported.

// prefixes caches each root's path below its repository top ("svc/", or ""
// at the top). It cannot change while the directory exists.
var prefixes sync.Map

// repoPrefix returns root's path below the top of its repository, with a
// trailing slash, or "" when root is the top.
func repoPrefix(ctx context.Context, root string) (string, error) {
	if v, ok := prefixes.Load(root); ok {
		return v.(string), nil
	}
	out, err := readOnlyGit(ctx, root, "rev-parse", "--show-prefix")
	if err != nil {
		return "", err
	}
	p := strings.TrimSpace(string(out))
	prefixes.Store(root, p)
	return p, nil
}

// WorkingTreeStatus runs `git status --porcelain=v1 -z` over root and returns
// the parsed entries, with paths relative to root, and the raw output (stable
// for a given tree state, so usable as a fingerprint). A rename from outside
// root is reported as an addition.
func WorkingTreeStatus(ctx context.Context, root string) ([]StatusEntry, []byte, error) {
	return workingTreeStatus(ctx, root, "normal")
}

// TrackedChanges lists the tracked files changed in root's working tree, for
// prompt grounding. HEAD is not read here: a caller reads it from the git
// directory (Repo.HeadSHA), which costs no process. Untracked files are not
// listed, because finding them walks every directory, which is most of what
// status costs on a large checkout (60 ms without, 160-200 ms with, on a
// 17,700-file tree).
func TrackedChanges(ctx context.Context, root string) ([]string, error) {
	entries, _, err := workingTreeStatus(ctx, root, "no")
	if err != nil {
		return nil, err
	}
	changed := make([]string, 0, len(entries))
	for _, e := range entries {
		changed = append(changed, e.Path)
	}
	return changed, nil
}

// TrackedFiles lists the files git tracks under pathspec in root, through
// the read-only runner (fsmonitor off). An error when git or the repository
// is absent.
func TrackedFiles(ctx context.Context, root string, pathspec ...string) ([]string, error) {
	out, err := readOnlyGit(ctx, root, append([]string{"ls-files", "-z", "--"}, pathspec...)...)
	if err != nil {
		return nil, err
	}
	return splitNUL(out), nil
}

func splitNUL(out []byte) []string {
	var files []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			files = append(files, p)
		}
	}
	return files
}

// ErrNoGit is a machine with no git executable on PATH.
var ErrNoGit = errors.New("git: no git executable on PATH")

// TrackedFilesAnyOwner is TrackedFiles for a check that must have an answer.
// git refuses a repository another user owns, because that repository's
// configuration could name programs to run; every such setting is turned off
// here (gitexec), so a refusal for that reason alone is asked again. A
// directory in no repository has no tracked files, which is not an error.
func TrackedFilesAnyOwner(ctx context.Context, root string, pathspec ...string) ([]string, error) {
	if gitBinary() == "" {
		return nil, ErrNoGit
	}
	files, err := TrackedFiles(ctx, root, pathspec...)
	if err != nil && ctx.Err() == nil && strings.Contains(err.Error(), "dubious ownership") {
		out, serr := readOnlyGit(ctx, root, append([]string{"-c", "safe.directory=*", "ls-files", "-z", "--"}, pathspec...)...)
		if err = serr; err == nil {
			files = splitNUL(out)
		}
	}
	if err != nil && ctx.Err() == nil && strings.Contains(err.Error(), "not a git repository") {
		return nil, nil
	}
	return files, err
}

// ChangedFiles lists every file that differs between root's working tree
// and HEAD: modified, added, deleted, untracked, and for a rename both the
// new path and the old one. Untracked files are listed one by one, never as
// the directory that holds them, so a new file in a new directory is named
// as itself.
func ChangedFiles(ctx context.Context, root string) ([]string, error) {
	entries, _, err := workingTreeStatus(ctx, root, "all")
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Path)
		if e.OrigPath != "" {
			out = append(out, e.OrigPath)
		}
	}
	return out, nil
}

func workingTreeStatus(ctx context.Context, root, untracked string, extra ...string) ([]StatusEntry, []byte, error) {
	prefix, err := repoPrefix(ctx, root)
	if err != nil {
		return nil, nil, err
	}
	args := append([]string{"status", "--porcelain=v1", "-z", "--untracked-files=" + untracked}, extra...)
	out, err := readOnlyGit(ctx, root, append(args, "--", ".")...)
	if err != nil {
		return nil, nil, err
	}
	entries := ParsePorcelainZ(out)
	if prefix != "" {
		kept := entries[:0]
		for _, e := range entries {
			p, ok := strings.CutPrefix(e.Path, prefix)
			if !ok {
				continue
			}
			e.Path = p
			if e.OrigPath != "" {
				e.OrigPath, ok = strings.CutPrefix(e.OrigPath, prefix)
				if !ok {
					e.OrigPath = ""
				}
			}
			kept = append(kept, e)
		}
		entries = kept
	}
	return entries, out, nil
}

// WorkingTreeDiff runs `git diff --unified=0 -M <base>` in root: the working
// tree against base, with renames detected, zero context lines, and no
// external diff driver or textconv filter. --relative limits it to root and
// prints paths relative to it. The a/ and b/ prefixes are pinned, so a user's
// diff.mnemonicPrefix (c/ and w/) or diff.noprefix cannot change them.
func WorkingTreeDiff(ctx context.Context, root, base string) ([]byte, error) {
	if strings.HasPrefix(base, "-") {
		return nil, errBadRevision(base)
	}
	return readOnlyGit(ctx, root, "diff", "--unified=0", "-M", "--no-color", "--no-ext-diff", "--no-textconv",
		"--relative", "--src-prefix=a/", "--dst-prefix=b/", base, "--")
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

// BlobsAt reads each path's content (relative to root) as committed at rev, with one
// `git cat-file --batch` and no filter or textconv (the bytes git stores). A
// path rev does not hold, or one whose name holds a newline (which the batch
// protocol cannot carry), is left out of the map.
func BlobsAt(ctx context.Context, root, rev string, paths []string) (map[string][]byte, error) {
	if strings.HasPrefix(rev, "-") {
		return nil, errBadRevision(rev)
	}
	prefix, err := repoPrefix(ctx, root)
	if err != nil {
		return nil, err
	}
	rev = commitOnce(ctx, root, rev)
	var in bytes.Buffer
	var asked []string
	for _, p := range paths {
		if p == "" || strings.ContainsAny(p, "\n\r") {
			continue
		}
		in.WriteString(rev + ":" + prefix + p + "\n")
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

// commitOnce is rev as a full commit id, for a batch that names it once per
// path. Git resolves a branch or HEAD anew for every line, opening the ref
// files each time; where opening a file is slow (a scanner on access), 4,800
// paths took minutes that way and a second by id. A revision that is no commit
// is returned as it is: git then says so for each path.
func commitOnce(ctx context.Context, root, rev string) string {
	if rev == "" {
		return rev // ":path" is the file in the index
	}
	if id, err := RevParse(ctx, root, rev); err == nil && id != "" {
		return id
	}
	return rev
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

// ChangedPaths is the change set `graphlume verify` checks when it is not
// given one: every path that differs between base and the working tree,
// relative to root, sorted by path.
//
// With base "" it is `git status --porcelain=v1 -z --find-renames
// --untracked-files=all` over root: staged, unstaged and untracked changes
// against HEAD, a rename as one entry. Untracked files are listed one by one,
// so a file in a new directory is named rather than hidden behind "dir/".
// With a base it is `git diff --name-status -z -M <base>` (the working tree
// against base, committed changes included) plus the untracked files.
func ChangedPaths(ctx context.Context, root, base string) ([]StatusEntry, error) {
	if strings.HasPrefix(base, "-") {
		return nil, errBadRevision(base)
	}
	status, _, err := workingTreeStatus(ctx, root, "all", "--find-renames")
	if err != nil {
		return nil, err
	}
	entries := status
	if base != "" {
		args := []string{"diff", "--name-status", "-z", "-M", "--no-ext-diff", "--no-textconv", "--relative", base}
		if !slices.ContainsFunc(status, func(e StatusEntry) bool { return !e.Untracked() }) {
			// No tracked file differs from HEAD, so HEAD is what the working
			// tree holds. Against HEAD git finds renames in its own objects;
			// against the working tree it opens every added file, which took
			// 40 s for a branch of 4,800 files instead of 2.
			args = append(args, "HEAD")
		}
		out, err := readOnlyGit(ctx, root, append(args, "--")...)
		if err != nil {
			return nil, err
		}
		entries = parseNameStatusZ(out)
		for _, e := range status {
			if e.Untracked() {
				entries = append(entries, e)
			}
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

// ChangedPathsBetween is every path that differs between two committed
// revisions, relative to root, sorted by path: `git diff --name-status -z -M
// <base> <head>`. The working tree is not read, so a pull request fetched into
// a ref is described as committed, whatever the checkout holds.
func ChangedPathsBetween(ctx context.Context, root, base, head string) ([]StatusEntry, error) {
	for _, rev := range []string{base, head} {
		if rev == "" || strings.HasPrefix(rev, "-") {
			return nil, errBadRevision(rev)
		}
	}
	out, err := readOnlyGit(ctx, root, "diff", "--name-status", "-z", "-M", "--no-ext-diff", "--no-textconv",
		"--relative", base, head, "--")
	if err != nil {
		return nil, err
	}
	entries := parseNameStatusZ(out)
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

// StagedPaths is every path that differs between base and the index, relative
// to root, sorted by path: what a commit made now would change. A path's staged
// content is BlobsAt with an empty revision.
func StagedPaths(ctx context.Context, root, base string) ([]StatusEntry, error) {
	if base == "" || strings.HasPrefix(base, "-") {
		return nil, errBadRevision(base)
	}
	out, err := readOnlyGit(ctx, root, "diff", "--name-status", "-z", "-M", "--no-ext-diff", "--no-textconv",
		"--relative", "--cached", base, "--")
	if err != nil {
		return nil, err
	}
	entries := parseNameStatusZ(out)
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

// parseNameStatusZ parses `git diff --name-status -z`: a status field ("M",
// "A", "D", or "R"/"C" followed by a similarity score), then the path, or for
// a rename or copy the old path and the new one, each NUL-terminated.
func parseNameStatusZ(out []byte) []StatusEntry {
	var entries []StatusEntry
	fields := bytes.Split(out, []byte{0})
	for i := 0; i+1 < len(fields); i++ {
		code := fields[i]
		if len(code) == 0 {
			continue
		}
		e := StatusEntry{X: code[0], Y: ' '}
		if (e.X == 'R' || e.X == 'C') && i+2 < len(fields) {
			e.OrigPath = normPath(string(fields[i+1]))
			e.Path = normPath(string(fields[i+2]))
			i += 2
		} else {
			e.Path = normPath(string(fields[i+1]))
			i++
		}
		if e.Path != "" {
			entries = append(entries, e)
		}
	}
	return entries
}

// RangeDiff is the zero-context patch from base to head in root, for a reader
// that shows the lines a change touched. head is a revision, or WORKTREE (the
// working tree) or STAGED (the index). Flags are pinned as in WorkingTreeDiff.
func RangeDiff(ctx context.Context, root, base, head string) ([]byte, error) {
	if strings.HasPrefix(base, "-") {
		return nil, errBadRevision(base)
	}
	if strings.HasPrefix(head, "-") {
		return nil, errBadRevision(head)
	}
	args := []string{"diff", "--unified=0", "-M", "--no-color", "--no-ext-diff", "--no-textconv",
		"--relative", "--src-prefix=a/", "--dst-prefix=b/"}
	switch strings.ToUpper(head) {
	case "WORKTREE":
		args = append(args, base)
	case "STAGED":
		args = append(args, "--cached", base)
	default:
		args = append(args, base, head)
	}
	return readOnlyGit(ctx, root, append(args, "--")...)
}

// MergeBase is the best common ancestor of a and b in root, as a commit id.
func MergeBase(ctx context.Context, root, a, b string) (string, error) {
	if strings.HasPrefix(a, "-") {
		return "", errBadRevision(a)
	}
	if strings.HasPrefix(b, "-") {
		return "", errBadRevision(b)
	}
	out, err := readOnlyGit(ctx, root, "merge-base", a, b)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}
