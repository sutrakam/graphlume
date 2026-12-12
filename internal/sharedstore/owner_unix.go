//go:build !windows

package sharedstore

import (
	"fmt"
	"os"
	"syscall"
)

// checkOwner refuses a store path another user owns, or one that users other
// than its owner can write: either could have put an index there.
func checkOwner(path string, fi os.FileInfo) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if me := currentUID(); int(st.Uid) != me {
		return fmt.Errorf("the shared store %s is owned by uid %d, not by you (uid %d), so GraphLume does not use it", path, st.Uid, me)
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("the shared store %s is writable by other users (mode %v), so GraphLume does not use it", path, fi.Mode().Perm())
	}
	return nil
}

// foreignOrReadOnly reports whether the directory at path is owned by another
// user, or this user cannot write it: a checkout shared between users.
func foreignOrReadOnly(path string, fi os.FileInfo) bool {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != currentUID() {
		return true
	}
	return syscall.Access(path, 2) != nil // W_OK
}
