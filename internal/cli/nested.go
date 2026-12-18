package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
)

// keepNestedHelp is the --keep-nested flag's help, shared by init and index.
const keepNestedHelp = "keep the indexes of sub-folders this index covers (by default they are removed once this index is published)"

// nestedOutcome is what happened to one sub-folder's own index after the
// parent's index was published.
type nestedOutcome struct {
	// Folder is repository-relative and slash-separated.
	Folder  string   `json:"folder"`
	Removed bool     `json:"removed"`
	Actions []string `json:"actions,omitempty"`
	// Kept says why it was not removed.
	Kept string `json:"kept,omitempty"`
	// own marks an index kept because the folder is a project of its own;
	// nothing is printed for it, since nothing is left to do about it.
	own bool
}

// gitTopOf is the nearest folder at or above dir that holds a .git entry (a
// directory, or the file a submodule or linked work tree has), or "".
func gitTopOf(dir string) string {
	dir = filepath.Clean(dir)
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
}

// ownProject says why the index in child, a folder below root, belongs to a
// project of its own and is not the parent's to remove, or "" when child is
// part of the repository root is in. A parent folder that merely holds
// several repositories covers their files when it is indexed, but each of
// them is still a project somebody set up and may be serving from.
func ownProject(root, child string) string {
	top := gitTopOf(root)
	if top == "" {
		return "this folder is not in a git repository, so an index below it is taken to be a project of its own"
	}
	if gitTopOf(child) != top {
		return "it is in a git repository of its own"
	}
	return ""
}

// nestedParts are what goes with a sub-folder's index: its processes, the
// index itself, its compiler cache and its registry entry. Its agent wiring
// (.mcp.json, AGENTS.md, .claude settings) stays: none of it names the
// sub-folder's index, and `graphlume serve` started there finds the parent's.
// Its git hooks stay too: they are usually the parent's own, in the same
// repository, and in a repository of its own they now index the parent.
func nestedParts() partSet {
	return partSet{partProcesses: true, partIndex: true, partCache: true, partRegistry: true}
}

// removeNestedIndexes removes the index of every sub-folder the parent's walk
// found one in, when that sub-folder is part of the parent's own git
// repository; the index of any other project is never removed (ownProject).
// It runs only after the parent's index is published, so a failed or
// cancelled run never removes anything. An index another run holds is left
// for the next pass.
func removeNestedIndexes(root, home string, folders []string) []nestedOutcome {
	var out []nestedOutcome
	for _, rel := range folders {
		child := filepath.Join(root, filepath.FromSlash(rel))
		o := nestedOutcome{Folder: rel}
		if _, err := os.Stat(projectIndexPath(child)); err != nil {
			// A .graphlume folder with no index in it (an audit log, a
			// half-finished init) is not an index to reconcile.
			continue
		}
		if why := ownProject(root, child); why != "" {
			o.Kept, o.own = why, true
			out = append(out, o)
			continue
		}
		lockPath := filepath.Join(child, IndexDir, "reindex.lock")
		lock, err := fs.TryLock(lockPath)
		if errors.Is(err, fs.ErrLocked) {
			o.Kept = "in use (" + lockHolder(lockPath) + "); it is removed on a later run"
			out = append(out, o)
			continue
		}
		if err != nil {
			o.Kept = "its lock could not be taken: " + err.Error()
			out = append(out, o)
			continue
		}
		if why := projectCleanRefusal(child, home); why != "" {
			_ = lock.Unlock()
			o.Kept = why
			out = append(out, o)
			continue
		}
		res := runParts(targetFor("", "", child), home, nestedParts(), false)
		_ = lock.Unlock()
		o.Actions = res.texts()
		if res.Err != nil {
			o.Kept = "not all of it could be removed: " + res.Err.Error()
		} else {
			o.Removed = true
		}
		out = append(out, o)
	}
	return out
}

// writeNestedOutcomes says what happened to each sub-folder's index. It is
// printed under --quiet too: removing an index is not progress.
func writeNestedOutcomes(w io.Writer, root string, outcomes []nestedOutcome) {
	for _, o := range outcomes {
		if o.own {
			continue
		}
		if o.Removed {
			_, _ = fmt.Fprintf(w, "Removed the index in %s/: it is covered by this index of %s, which is ready to use.\n", o.Folder, root)
			for _, a := range o.Actions {
				if !strings.HasPrefix(a, "Removed "+IndexDir) {
					_, _ = fmt.Fprintf(w, "  %s\n", a)
				}
			}
			continue
		}
		_, _ = fmt.Fprintf(w, "Kept the index in %s/ (%s). It is covered by this index of %s; remove it with: graphlume clean --target %s\n",
			o.Folder, o.Kept, root, filepath.Join(root, filepath.FromSlash(o.Folder)))
	}
}

// settleNested is what an index pass does, once its revision is published,
// with the sub-folder indexes its walk found: nothing under --keep-nested;
// under init, note them for init to remove once resolution has finished
// too; otherwise remove them now.
func (g *Global) settleNested(root string, found []string) []nestedOutcome {
	if len(found) == 0 || g.keepNested {
		return nil
	}
	if g.nestedAfterResolve {
		g.nestedFound = found
		return nil
	}
	home, _ := os.UserHomeDir()
	return removeNestedIndexes(root, home, found)
}

// ownFolderOnly are commands that act on the folder they are run in and never
// on an index above it: clean in a sub-folder must not clean the parent.
var ownFolderOnly = map[string]bool{"clean": true}

// coveringIndex is the project above dir whose index holds files under dir,
// or "" when dir has an index of its own, no folder above it has one, or the
// nearest that does leaves dir out (an ignored or excluded folder). Whether
// the index holds a file there is the test, not whether the folder could be
// indexed: it is what the index will answer for.
func coveringIndex(ctx context.Context, dir string) string {
	if ctx == nil {
		ctx = context.Background()
	}
	dir = filepath.Clean(dir)
	if _, err := os.Stat(projectIndexPath(dir)); err == nil {
		return ""
	}
	parent := filepath.Dir(dir)
	if parent == dir {
		return ""
	}
	above := nearestIndexedRoot(parent)
	if above == "" {
		return ""
	}
	rel, err := filepath.Rel(above, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	db, err := openReadOnlySingle(ctx, projectIndexPath(above))
	if err != nil {
		return ""
	}
	defer func() { _ = db.Close() }()
	prefix := filepath.ToSlash(rel) + "/"
	// '0' is the character after '/', so the range is every path under prefix.
	hi := strings.TrimSuffix(prefix, "/") + "0"
	var one int
	err = db.QueryRowContext(ctx, `SELECT 1 FROM files
		WHERE index_run_id = (SELECT id FROM index_runs WHERE committed = 1 ORDER BY id DESC LIMIT 1)
		  AND path >= ? AND path < ? LIMIT 1`, prefix, hi).Scan(&one)
	if err != nil {
		return ""
	}
	return above
}
