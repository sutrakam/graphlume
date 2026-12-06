//go:build !unix

package security

import "os"

// openNonBlocking opens name read-only. Off Unix there are no FIFOs in the
// file system namespace to block on.
func openNonBlocking(name string) (*os.File, error) {
	return os.Open(name) //nolint:gosec // G304: the caller names a file the local user chose
}
