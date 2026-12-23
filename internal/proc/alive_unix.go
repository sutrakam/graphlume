//go:build !windows

package proc

import (
	"errors"
	"syscall"
)

// Alive reports whether pid may still run: false only for a pid that is not
// positive or that the OS says names no process (ESRCH). Signal 0 delivers
// nothing; a process this user may not signal (EPERM) still runs.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}
