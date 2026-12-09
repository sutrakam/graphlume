package cli

import (
	stdctx "context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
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

// refuseTrackedIndexDir refuses a repository that commits .graphlume/. Every
// file there is GraphLume's own (the index, its locks, pid files, logs and
// caches); one the repository supplies is attacker-chosen content in a place
// GraphLume writes, a link to a file in the user's home included. git is run
// read-only, fsmonitor off. A git error, no git, or a directory that is not a
// repository gives nil: there is nothing committed to refuse.
func refuseTrackedIndexDir(root string) error {
	ctx, cancel := stdctx.WithTimeout(stdctx.Background(), 5*time.Second)
	defer cancel()
	files, err := git.TrackedFiles(ctx, root, IndexDir)
	if err != nil || len(files) == 0 {
		return nil //nolint:nilerr // no git or no repository: nothing is committed
	}
	return fmt.Errorf("%s/ is committed to this repository (%d files); GraphLume will not use it. Remove it from git: git rm -r --cached %s", IndexDir, len(files), IndexDir)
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
