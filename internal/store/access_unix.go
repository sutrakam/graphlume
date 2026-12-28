//go:build unix

package store

import "syscall"

// access asks the system whether this user may use path as mode says.
func access(path string, mode uint32) error { return syscall.Access(path, mode) }
