//go:build unix

package janitor

import (
	"errors"
	"syscall"
)

// processAlive reports whether a process with pid exists (signal 0 delivers
// nothing; EPERM means it exists but belongs to someone else).
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
