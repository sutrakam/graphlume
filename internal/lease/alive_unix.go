//go:build !windows

package lease

import (
	"errors"
	"syscall"
)

// processAlive is false only when the OS says no such process exists; a
// process this user may not signal (EPERM) still runs.
func processAlive(pid int) bool {
	return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}
