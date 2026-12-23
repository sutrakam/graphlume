//go:build darwin || freebsd || dragonfly

package store

import "golang.org/x/sys/unix"

// dirReadOnly reports whether this process cannot create files in dir: a
// read-only mount, or a directory it may not write. It writes nothing.
func dirReadOnly(dir string) bool {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err == nil && st.Flags&unix.MNT_RDONLY != 0 {
		return true
	}
	return unix.Access(dir, unix.W_OK) != nil
}
