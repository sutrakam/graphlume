package pipeline

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// readRegular reads rel, a slash path under root, only when the walk would
// have read it: a regular file, reached without leaving root. A symlink is
// refused whatever it points at, as the walk refuses it, and so is a FIFO,
// device or directory. maxBytes <= 0 means no cap.
//
// Paths handed in from a diff, the watcher or the index are bare names, and
// the entry behind one may have changed since it was discovered. Joining it to
// the root and opening it would follow a link out of the repository and put
// host data in the index, or block forever on a FIFO.
//
// The Lstat judges the final component; the read goes through
// security.ReadFileContained, which refuses a directory link out of root and
// opens without blocking, so an entry swapped after the Lstat is caught too.
func readRegular(root, rel string, maxBytes int64) ([]byte, error) {
	info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("read %q within %q: %w (%s)", rel, root, security.ErrNotRegular, info.Mode().Type())
	}
	b, _, err := security.ReadFileContained(root, rel, security.WithMaxBytes(maxBytes))
	return b, err
}

// refusedRead reports whether err is readRegular declining an entry the walk
// would not read, as opposed to failing to read one it would.
func refusedRead(err error) bool {
	return errors.Is(err, security.ErrNotRegular) || errors.Is(err, security.ErrOutsideRoot)
}
