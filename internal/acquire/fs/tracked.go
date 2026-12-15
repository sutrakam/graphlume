package fs

import (
	"bytes"
	"context"
	"os"
	"path"
	"time"

	"github.com/sutrakam/graphlume/internal/gitexec"
)

// # A tracked file is not ignored
//
// .gitignore keeps untracked files out of git; it has no say over a file git
// already tracks. A repository that tracks `tests/unity/test/testunity.c` and
// also says `test` in its .gitignore (cJSON does, for a binary of that name)
// has that file in its tree, and the walk dropped it, with the whole directory
// it sits in, because the rule matched. On cJSON that was 68 of 160 files: its
// test suite's helpers and 57 of the 142 call edges a blind sample found
// that GraphLume lacked.
//
// So the walk asks git once, `ls-files -ci --exclude-standard`, for the tracked
// files the rules exclude, and keeps them: a file named there is read, and a
// directory with one in it is entered, for those files and no others (an
// untracked file in it is still ignored, as in git). A rule in
// .graphlumeignore is the repository's word to GraphLume itself and is not
// overridden; neither is a config exclusion, which is tested before any ignore
// file. Not a git repository, or git failing, is the walk as it was.

// trackedIgnored is the tracked files the ignore rules exclude and the
// directories that hold them, by repo-relative slash path.
type trackedIgnored struct {
	files map[string]bool
	dirs  map[string]bool
}

// ownRuleExcludes reports whether the deciding rule is a .graphlumeignore one.
func ownRuleExcludes(p *pattern) bool { return p != nil && p.own }

// trackedIgnoredFiles reads the set once; it is empty for a tree git does not
// track.
func (w *Walker) trackedIgnoredFiles() *trackedIgnored {
	w.trackedIgnoredOnce.Do(func() { w.trackedIgnored = loadTrackedIgnored(w.root) })
	return w.trackedIgnored
}

func loadTrackedIgnored(root string) *trackedIgnored {
	out := &trackedIgnored{files: map[string]bool{}, dirs: map[string]bool{}}
	r, err := os.OpenRoot(root)
	if err != nil {
		return out
	}
	_, err = r.Lstat(".git")
	_ = r.Close()
	if err != nil {
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	data, err := gitexec.Command(ctx, root, "ls-files", "-z", "-c", "-i", "--exclude-standard").Output()
	if err != nil {
		return out
	}
	for _, raw := range bytes.Split(data, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		rel := string(raw)
		out.files[rel] = true
		for dir := path.Dir(rel); dir != "." && dir != "" && !out.dirs[dir]; dir = path.Dir(dir) {
			out.dirs[dir] = true
		}
	}
	return out
}
