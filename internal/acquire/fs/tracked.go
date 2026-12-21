package fs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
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
// file. Not a git repository, no git on PATH, or git refusing the repository
// (it exits with an error, the same on every run) is the walk as it was.
//
// git that does not answer in time, or is killed, is an error of the walk. An
// empty set there dropped every tracked file the rules cover from that one
// walk, and an incremental index then deleted them while they were on disk
// (.gitleaks.toml in gitleaks, after a kill -9; the next index put it back).

// trackedIgnored is the tracked files the ignore rules exclude and the
// directories that hold them, by repo-relative slash path.
type trackedIgnored struct {
	files map[string]bool
	dirs  map[string]bool
}

// ownRuleExcludes reports whether the deciding rule is a .graphlumeignore one.
func ownRuleExcludes(p *pattern) bool { return p != nil && p.own }

// trackedIgnoredFiles reads the set once; it is empty for a tree git does not
// track. The error is git not answering (see gitList).
func (st *walkState) trackedIgnoredFiles() (*trackedIgnored, error) {
	st.trackedIgnoredOnce.Do(func() { st.trackedIgnored, st.trackedIgnoredErr = loadTrackedIgnored(st.w.root) })
	return st.trackedIgnored, st.trackedIgnoredErr
}

func loadTrackedIgnored(root string) (*trackedIgnored, error) {
	out := &trackedIgnored{files: map[string]bool{}, dirs: map[string]bool{}}
	data, ok, err := gitList(root, "ls-files", "-z", "-c", "-i", "--exclude-standard")
	if err != nil || !ok {
		return out, err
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
	return out, nil
}

// gitListTimeout bounds one git listing. It is generous: a listing that is
// cut off is an error of the walk, not an empty answer.
var gitListTimeout = 60 * time.Second

// gitList runs a git listing in root. ok is false, with no error, when root
// is not a git work tree, git is not on PATH, or git exits with an error
// status twice: answers that are the same on every run. Any failure is tried
// once more; a git that still does not finish within gitListTimeout, or is
// killed by a signal, is reported as an error, so the walk fails instead of
// taking a different set of files this one time.
func gitList(root string, args ...string) (data []byte, ok bool, err error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, false, nil //nolint:nilerr // not a git work tree: ok says so
	}
	_, err = r.Lstat(".git")
	_ = r.Close()
	if err != nil {
		return nil, false, nil //nolint:nilerr // not a git work tree: ok says so
	}
	for attempt := 0; ; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), gitListTimeout)
		cmd := gitexec.Command(ctx, root, args...)
		// A process git started can keep the output pipe open after git is
		// killed at the deadline; stop waiting for it soon after.
		cmd.WaitDelay = 2 * time.Second
		data, err = cmd.Output()
		timedOut := ctx.Err() != nil
		cancel()
		if err == nil {
			return data, true, nil
		}
		if errors.Is(err, exec.ErrNotFound) {
			return nil, false, nil
		}
		if attempt == 0 {
			continue // any failure is tried once more
		}
		var exit *exec.ExitError
		if timedOut || (errors.As(err, &exit) && !exit.Exited()) {
			return nil, false, fmt.Errorf("git %s in %s did not answer: %w", args[0], root, err)
		}
		return nil, false, nil
	}
}
