//go:build !windows

package procreg

import (
	"os"
	"syscall"
)

// ownedByMe reports whether path is owned by the current user.
func ownedByMe(path string) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
