//go:build !windows

package config

import (
	"os"
	"syscall"
)

// dirInode is the inode of dir, or 0 when it cannot be read.
func dirInode(dir string) uint64 {
	fi, err := os.Stat(dir)
	if err != nil {
		return 0
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Ino) //nolint:unconvert // Ino is not uint64 on every Unix
	}
	return 0
}
