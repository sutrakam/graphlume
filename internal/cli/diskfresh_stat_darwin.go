//go:build darwin

package cli

import (
	"os"
	"syscall"
)

// statKey is what a stat says of a file or directory, to tell whether it
// changed since: size, modification time, inode change time (which every
// write and metadata change stamps, and no program can set) and the inode.
type statKey struct {
	size, mtime, ctime int64
	ino                uint64
	mode               os.FileMode
}

func statKeyOf(fi os.FileInfo) statKey {
	k := statKey{size: fi.Size(), mtime: fi.ModTime().UnixNano(), mode: fi.Mode()}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st != nil {
		k.ctime = st.Ctimespec.Nano()
		k.ino = st.Ino
	}
	return k
}

// when is the time a write last stamped: the change time where there is one.
func (k statKey) when() int64 {
	if k.ctime != 0 {
		return k.ctime
	}
	return k.mtime
}
