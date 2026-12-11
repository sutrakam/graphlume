package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	iofs "io/fs"
	"path"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/gitexec"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// Switch names a branch switch: From is the commit the index was last
// stamped at (model.IndexRun.GitRevision), To the commit HEAD names now.
//
// A switch is told by git which files differ, so the pass neither walks nor
// hashes the tree: the changed paths are the diff of the two commits plus
// what the working tree holds beyond To (git status). Everything the pass
// changes is written in one write pass and resolved once at its end.
//
// What git cannot name is an edit the index took in and that was then
// discarded with no pass in between. The pass therefore leaves the run's
// verification anchor (index_runs.started_unix) where it was, so the next
// ordinary pass reads every file touched since the last full comparison and
// finds such a file.
type Switch struct {
	From, To string
}

// on reports whether s names two different commits.
func (s Switch) on() bool { return s.From != "" && s.To != "" && s.From != s.To }

// switchChanges is the changes of a switch from sw.From to sw.To, and how
// many files the run holds (for the bulk threshold). ok is false when the
// switch cannot be taken from git (no repository, a commit git does not know,
// an index not stamped at sw.From, a directory git names as one entry such as
// a submodule or nested repository): the caller compares the tree instead.
// The revisions come from the index database, so git is told they are not
// options (--end-of-options).
//
// A path is a change when git names it, the walker would take it, and it is
// on disk or in the index: added when only on disk, deleted when only in the
// index, modified when both. Unchanged files are not listed.
func switchChanges(ctx context.Context, reg *registry.Registry, runID int64, walker *fs.Walker, sw Switch) (changes []FileChange, files int, ok bool, err error) {
	if !sw.on() {
		return nil, 0, false, nil
	}
	run, err := reg.Run(ctx, runID)
	if err != nil {
		return nil, 0, false, fmt.Errorf("read run %d: %w", runID, err)
	}
	if run.GitRevision != sw.From {
		return nil, 0, false, nil
	}
	if n, err := reg.PendingChangeCount(ctx, runID); err != nil || n > 0 {
		// An earlier pass left files it did not apply; only a comparison
		// of the tree knows them all.
		return nil, 0, false, err
	}
	root := walker.Root()
	named, err := gitPaths(ctx, root, "diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--relative", "--end-of-options", sw.From, sw.To, "--")
	if err != nil {
		return nil, 0, false, nil
	}
	// Status lines are "XY path"; with --no-renames every entry is one path,
	// named from the top of the repository whatever directory git runs in.
	status, err := gitPaths(ctx, root, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames", "--", ".")
	if err != nil {
		return nil, 0, false, nil
	}
	prefix, err := gitexec.Command(ctx, root, "rev-parse", "--show-prefix").Output()
	if err != nil {
		return nil, 0, false, nil
	}
	under := string(bytes.TrimSpace(prefix))
	for _, p := range status {
		if len(p) > 3 && strings.HasPrefix(p[3:], under) {
			named = append(named, p[3+len(under):])
		}
	}

	indexed, err := reg.Files(ctx, runID)
	if err != nil {
		return nil, 0, false, fmt.Errorf("read indexed files: %w", err)
	}
	have := make(map[string]bool, len(indexed))
	for _, f := range indexed {
		have[f.Path] = true
	}
	ignored := walker.IgnorePredicate()
	seen := map[string]bool{}
	for _, p := range named {
		p = strings.TrimSuffix(p, "/")
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		taken := !ignoredPath(ignored, p)
		if taken {
			fi, err := security.LstatContained(root, p)
			if err == nil && fi.IsDir() {
				// A directory git names as one entry (a submodule, an
				// untracked nested repository): the walk takes the files
				// inside it, which git does not name. Compare the tree.
				return nil, 0, false, nil
			}
			if err != nil {
				if !errors.Is(err, iofs.ErrNotExist) {
					// Not ours to judge here: reindexOne records a link
					// escape or an unreadable entry as the walk would.
					changes = append(changes, FileChange{Path: p, Kind: kindOf(have[p])})
					continue
				}
				taken = false
			}
		}
		switch {
		case taken:
			changes = append(changes, FileChange{Path: p, Kind: kindOf(have[p])})
		case have[p]:
			changes = append(changes, FileChange{Path: p, Kind: ChangeDeleted})
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	return changes, len(indexed), true, nil
}

// kindOf is the change for a path on disk: modified when the index holds it.
func kindOf(indexed bool) ChangeKind {
	if indexed {
		return ChangeModified
	}
	return ChangeAdded
}

// ignoredPath reports whether the walk would leave p out: the file itself or
// any directory above it.
func ignoredPath(ignored func(string, bool) bool, p string) bool {
	if ignored(p, false) {
		return true
	}
	for dir := path.Dir(p); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if ignored(dir, true) {
			return true
		}
	}
	return false
}

// gitPaths runs git in dir and splits its NUL-separated output.
func gitPaths(ctx context.Context, dir string, args ...string) ([]string, error) {
	out, err := gitexec.Command(ctx, dir, args...).Output()
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) > 0 {
			paths = append(paths, string(p))
		}
	}
	return paths, nil
}
