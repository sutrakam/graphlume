package cli

import (
	"errors"
	"io/fs"
	"os"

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
