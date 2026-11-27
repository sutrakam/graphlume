//go:build unix

package fetch

import "syscall"

// setFileLimit sets this process's RLIMIT_FSIZE: every write past limit
// bytes fails, as on a full disk. The edge tests' child processes use it.
func setFileLimit(limit uint64) error {
	return syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: limit, Max: limit})
}
