//go:build !windows

package instrfile

import (
	"io/fs"
	"os"
	"syscall"
)

// multiLinked reports whether the file has more than one name.
func multiLinked(_ *os.Root, _ string, fi fs.FileInfo) (bool, error) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Nlink > 1, nil
}
