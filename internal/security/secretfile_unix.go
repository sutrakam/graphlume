//go:build unix

package security

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func checkSecretOwnership(_ string, fi os.FileInfo) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("its owner cannot be read")
	}
	if uid := os.Getuid(); st.Uid != uint32(uid) { //nolint:gosec // a uid is never negative on unix
		return fmt.Errorf("owned by uid %d, not the current user (uid %d)", st.Uid, uid)
	}
	if perm := fi.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("group or others may use it (mode %04o); it must be 0600", perm)
	}
	return nil
}
