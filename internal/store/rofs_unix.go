//go:build unix && !linux && !darwin && !freebsd && !dragonfly && !openbsd && !netbsd

package store

import "golang.org/x/sys/unix"

// dirReadOnly reports whether this process cannot create files in dir.
// It writes nothing.
func dirReadOnly(dir string) bool {
	return unix.Access(dir, unix.W_OK) != nil
}
