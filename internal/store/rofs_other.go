//go:build !unix && !windows

package store

// dirReadOnly is not known on this platform; the reader opens normally.
func dirReadOnly(string) bool { return false }
