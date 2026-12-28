package cli

import (
	stdctx "context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/store"
)

// refuseLinkedIndexDir refuses an index directory that is a symbolic link, or
// anything but a plain directory. A repository can commit .graphlume as a
// link to any directory the user can write; following it would put the
// index, its -wal and -shm, reindex.lock and .gitignore there, outside the
// repository, and would read an index from there. A directory that does not
// exist yet is fine: it is created as a real one.
//
// store.Open refuses the same for every database it opens; this check runs
// before anything else is created in the directory.
func refuseLinkedIndexDir(dir string) error {
	fi, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return &store.ErrLinkedIndexPath{Path: dir}
	}
	return nil
}

// anyCase before a git pathspec matches it in any case. git compares paths by
// case, but the file systems of macOS and Windows open .GraphLume/ as
// .graphlume/.
const anyCase = ":(icase)"

// refuseTrackedIndexDir refuses a repository that commits .graphlume/. Every
// file there is GraphLume's own (the index, its locks, pid files, logs and
// caches); one the repository supplies is attacker-chosen content in a place
// GraphLume writes, a link to a file in the user's home included. git is run
// read-only, fsmonitor off. A directory that is not a repository gives nil:
// there is nothing committed to refuse. A git that fails, or does not answer
// in time, is refused: it has not said that nothing is committed, and neither
// a slow machine nor a repository git cannot read must be a way past the
// check. A repository another user owns is read all the same. On a machine
// with no git the check is not made; the stamp every index is checked for
// (indextrust.go) still keeps a committed one from being read. Outside any
// repository git is not started at all (outsideAnyRepository): every command
// makes this check, and starting git for nothing was most of its cost.
func refuseTrackedIndexDir(root string) error {
	return refuseTrackedIndexDirWithin(root, trackedIndexDirLimit)
}

// trackedIndexDirLimit bounds the git read of refuseTrackedIndexDir. git
// answers in milliseconds on an idle machine; at 5 s a loaded one ran past it.
const trackedIndexDirLimit = 30 * time.Second

func refuseTrackedIndexDirWithin(root string, limit time.Duration) error {
	if outsideAnyRepository(root) {
		return nil
	}
	ctx, cancel := stdctx.WithTimeout(stdctx.Background(), limit)
	defer cancel()
	files, err := git.TrackedFilesAnyOwner(ctx, root, anyCase+IndexDir)
	if err != nil && ctx.Err() != nil {
		return fmt.Errorf("could not check whether %s/ is committed to this repository: git did not answer within %s; GraphLume does not use an index it could not check. Run the command again when the machine is less busy", IndexDir, limit)
	}
	if err != nil && !errors.Is(err, git.ErrNoGit) {
		return fmt.Errorf("could not check whether %s/ is committed to this repository: %w; GraphLume does not use an index it could not check. Run 'git status' here to see what is wrong with the repository", IndexDir, err)
	}
	if len(files) == 0 {
		return nil
	}
	return fmt.Errorf("%s/ is committed to this repository (%d files); GraphLume will not use it. Remove it from git: git rm -r --cached %s", IndexDir, len(files), IndexDir)
}

// outsideAnyRepository reports whether git, started in dir, would find no
// repository: GIT_DIR is unset and neither dir nor any directory above it
// holds a .git entry (a directory, or the file a linked worktree or
// submodule has). dir's links are resolved first, as git sees the physical
// directory it was started in. When in doubt (a path that cannot be
// resolved, a .git that cannot be read) it reports false, so git is asked.
func outsideAnyRepository(dir string) bool {
	if os.Getenv("GIT_DIR") != "" {
		return false
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return false
	}
	for {
		if _, err := os.Lstat(filepath.Join(abs, ".git")); !errors.Is(err, fs.ErrNotExist) { //nolint:gosec // G703: only probed for existence, never opened
			return false
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return true
		}
		abs = parent
	}
}

// refuseTrackedIndexDirAt is refuseTrackedIndexDir for a caller that holds
// the index directory rather than the repository root. A directory not named
// .graphlume (an index kept elsewhere, a staging directory) is not checked.
func refuseTrackedIndexDirAt(dir string) error {
	if filepath.Base(dir) != IndexDir {
		return nil
	}
	return refuseTrackedIndexDir(filepath.Dir(dir))
}
