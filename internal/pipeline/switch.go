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

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/gitexec"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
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
// discarded with no pass in between. The switch checks every other indexed
// file by its size and time (reading it when those do not settle it), so a
// run of switches keeps no such file. What it cannot see is a file the walk
// would take that git neither tracks nor lists (excluded outside the
// repository's ignore files), so the pass leaves the run's verification
// anchor (index_runs.started_unix) where it was, and the next ordinary pass
// reads every file touched since the last full comparison.
type Switch struct {
	From, To string
}

// on reports whether s names two different commits.
func (s Switch) on() bool { return s.From != "" && s.To != "" && s.From != s.To }

// switchChanges is the changes of a switch from sw.From to sw.To, and how
// many files the run holds (for the bulk threshold). ok is false when the
// switch cannot be taken from git (no repository, a commit git does not know,
// an index not stamped at sw.From, a directory git names as one entry such as
// a submodule or nested repository, a changed ignore, attributes or
// configuration file, a path below an ignore file IgnorePredicate does not
// read): the caller compares the tree instead.
// The revisions come from the index database, so git is told they are not
// options (--end-of-options).
//
// A path is a change when git names it, the walker would take it, and it is
// on disk or in the index: added when only on disk, deleted when only in the
// index, modified when both and the content is not what the index holds.
// Unchanged files are not listed.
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

	for _, p := range named {
		p = strings.TrimSuffix(p, "/")
		if p == config.RepoConfigName || fs.ShapesWalk(p) {
			// An ignore, attributes or configuration file changes which
			// files the walk takes or how it classes them, and git names
			// none of those files.
			return nil, 0, false, nil
		}
	}

	indexed, err := reg.Files(ctx, runID)
	if err != nil {
		return nil, 0, false, fmt.Errorf("read indexed files: %w", err)
	}
	have := make(map[string]*model.File, len(indexed))
	for i := range indexed {
		have[indexed[i].Path] = &indexed[i]
	}
	probe, err := walker.Probe()
	if err != nil {
		return nil, 0, false, nil
	}
	defer func() { _ = probe.Close() }()
	same := func(f *model.File, fi iofs.FileInfo) bool { return sameAsIndexed(probe, f, fi, run.StartedUnix) }
	ignored := walker.IgnorePredicate()
	deeper := deeperIgnore(probe)
	staged := walker.StagedFiles()
	seen := map[string]bool{}
	for _, p := range named {
		p = strings.TrimSuffix(p, "/")
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		if deeper(p) {
			// Rules the predicate does not read apply here; only the walk
			// judges this path.
			return nil, 0, false, nil
		}
		taken := !ignoredPath(ignored, p)
		var fi iofs.FileInfo
		if taken {
			fi, err = probe.Lstat(p)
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
					changes = append(changes, FileChange{Path: p, Kind: kindOf(have[p] != nil)})
					continue
				}
				taken = false
			}
		}
		f := have[p]
		switch {
		case taken && f == nil:
			if _, ok := staged[p]; ok {
				// Written by a compiler pass, not the user (fs.StagedFiles).
				if sum, err := probe.Hash(p); err == nil && staged.Is(p, sum) {
					continue
				}
			}
			changes = append(changes, FileChange{Path: p, Kind: ChangeAdded})
		case taken:
			// A commit of edits the index already took in names files
			// whose content it holds.
			if !same(f, fi) {
				changes = append(changes, FileChange{Path: p, Kind: ChangeModified})
			}
		case f != nil:
			changes = append(changes, FileChange{Path: p, Kind: ChangeDeleted})
		}
	}
	// What git does not name: an edit the index took in and that was then
	// discarded, or an untracked file removed since. Each indexed file is
	// checked by its size and time, and read only when those do not settle
	// it, so back-to-back switches keep no such file.
	for i := range indexed {
		f := &indexed[i]
		if seen[f.Path] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, 0, false, err
		}
		fi, err := probe.Lstat(f.Path)
		switch {
		case errors.Is(err, iofs.ErrNotExist):
			changes = append(changes, FileChange{Path: f.Path, Kind: ChangeDeleted})
		case err != nil:
			changes = append(changes, FileChange{Path: f.Path, Kind: ChangeModified})
		case fi.IsDir():
			return nil, 0, false, nil
		case f.ContentHash == "":
			// Recorded as skipped (a link, a binary or oversized file):
			// its size and time are all the record holds.
			if fi.Size() != f.SizeBytes || fi.ModTime().Unix() != f.ModTimeUnix {
				changes = append(changes, FileChange{Path: f.Path, Kind: ChangeModified})
			}
		case !same(f, fi):
			changes = append(changes, FileChange{Path: f.Path, Kind: ChangeModified})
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

// sameAsIndexed reports whether the file f records still holds what the
// index took in: its extractor is this build's, and its size and time match
// a record settled before verifiedUnix (the rule of fs.Trust), or its content
// hashes the same.
func sameAsIndexed(probe *fs.Probe, f *model.File, fi iofs.FileInfo, verifiedUnix int64) bool {
	if f.ContentHash == "" || extractorStale(f) ||
		model.ParseErrorDependsOnRun(f.ParseError) {
		// A run-dependent stop is read again; see diffAgainst.
		return false
	}
	if fi.Size() == f.SizeBytes && fi.ModTime().Unix() == f.ModTimeUnix &&
		f.ModTimeUnix <= verifiedUnix-fs.RacyWindowSeconds {
		return true
	}
	sum, err := probe.Hash(f.Path)
	return err == nil && sum == f.ContentHash
}

// deeperIgnore reports whether an ignore file the predicate does not read
// (in a directory below the first level) lies on the way to a path.
func deeperIgnore(probe *fs.Probe) func(p string) bool {
	holds := map[string]bool{}
	return func(p string) bool {
		for dir := path.Dir(p); strings.Contains(dir, "/"); dir = path.Dir(dir) {
			has, known := holds[dir]
			if !known {
				has = probe.HasIgnoreFile(dir)
				holds[dir] = has
			}
			if has {
				return true
			}
		}
		return false
	}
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
