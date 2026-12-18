package git

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sutrakam/graphlume/internal/gitexec"
)

// OperationInProgress reports whether a multi-step git operation is in progress
// in the work tree at root, returning the operation name and true when any of
// rebase-merge, rebase-apply, MERGE_HEAD, CHERRY_PICK_HEAD, REVERT_HEAD,
// sequencer/, or BISECT_LOG exists in the resolved git directory.
func OperationInProgress(root string) (op string, ok bool) {
	gitDir, found := resolveGitDir(root)
	if !found {
		return "", false
	}
	markers := []struct {
		name string
		op   string
	}{
		{"rebase-merge", "rebase"},
		{"rebase-apply", "rebase"},
		{"MERGE_HEAD", "merge"},
		{"CHERRY_PICK_HEAD", "cherry-pick"},
		{"REVERT_HEAD", "revert"},
		{"sequencer", "sequencer"},
		{"BISECT_LOG", "bisect"},
	}
	for _, m := range markers {
		if _, err := os.Stat(filepath.Join(gitDir, m.name)); err == nil { //nolint:gosec // the work tree's own git directory
			return m.op, true
		}
	}
	return "", false
}

// resolveGitDir is the git directory of the work tree at root, as git itself
// resolves it, remembered per root.
//
// OperationInProgress runs before every tool call of `graphlume serve` (the
// edit check asks it first), and asking git each time was one `git rev-parse`
// process a call: 20 ms on a quiet machine, more than the query it preceded,
// and the floor under every answer's latency. A work tree's git directory
// does not move while its `.git` entry stands, so the answer is kept and
// re-asked only when that entry changed (dotGitProbe) or the directory is
// gone.
func resolveGitDir(root string) (string, bool) {
	if strings.TrimSpace(root) == "" {
		return "", false
	}
	probe := dotGitProbe(root)
	if v, hit := gitDirs.Load(root); hit {
		e := v.(gitDirEntry)
		if e.probe == probe && (!e.ok || isDir(e.dir)) {
			return e.dir, e.ok
		}
	}
	gitDirAsks.Add(1)
	dir, ok := askGitDir(root)
	gitDirs.Store(root, gitDirEntry{dir: dir, ok: ok, probe: probe})
	return dir, ok
}

// gitDirs remembers resolveGitDir's answers, keyed by root. A process asks
// about a handful of roots (its own work tree, the checkouts it routes to),
// so the map is not bounded.
var gitDirs sync.Map

// gitDirAsks counts the times git was asked, for the test that holds the
// count to one per work tree.
var gitDirAsks atomic.Int64

type gitDirEntry struct {
	dir   string
	ok    bool
	probe string
}

// askGitDir asks git, and reads the layout itself when git cannot say.
func askGitDir(root string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := gitexec.Command(ctx, root, "rev-parse", "--git-dir")
	if out, err := cmd.Output(); err == nil {
		dir := strings.TrimSpace(string(out))
		if dir != "" {
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(root, dir)
			}
			return filepath.Clean(dir), true
		}
	}
	return gitDirFor(root)
}

// dotGitProbe identifies the `.git` entry that decides root's git directory:
// the nearest one at or above root. A directory is identified by its path
// alone, since git creates and removes files in it all the time and it is
// still the same repository; a file (a linked worktree's or a submodule's
// pointer) by its size and modification time too, which `git worktree
// repair` and a moved worktree change. "" when there is none.
func dotGitProbe(root string) string {
	dir, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	for {
		candidate := filepath.Join(dir, ".git")
		if fi, err := os.Lstat(candidate); err == nil { //nolint:gosec // G703: probing for .git above the user-chosen project root; only stat'ed
			if fi.IsDir() {
				return candidate + "|dir"
			}
			return candidate + "|" + strconv.FormatInt(fi.Size(), 10) + "|" + strconv.FormatInt(fi.ModTime().UnixNano(), 10)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func isDir(path string) bool {
	fi, err := os.Stat(path) //nolint:gosec // G703: a git directory this process resolved; only stat'ed
	return err == nil && fi.IsDir()
}
