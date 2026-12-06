//go:build unix

package security

import (
	"os"
	"syscall"
)

// openNonBlocking opens name read-only with O_NONBLOCK: a FIFO or device
// returns at once. O_NONBLOCK has no effect on reads of a regular file.
func openNonBlocking(name string) (*os.File, error) {
	return os.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0) //nolint:gosec // G304: the caller names a file the local user chose
}
