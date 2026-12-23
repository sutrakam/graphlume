//go:build unix

package janitor

import (
	"io/fs"
	"os"
	"syscall"
)

// nonBlock opens an owner file without waiting on a FIFO or device.
const nonBlock = syscall.O_NONBLOCK

// ownedByMe reports whether fi belongs to the current user.
func ownedByMe(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

// privateMode reports whether only fi's owner can list or enter it.
func privateMode(fi fs.FileInfo) bool { return fi.Mode().Perm()&0o077 == 0 }
