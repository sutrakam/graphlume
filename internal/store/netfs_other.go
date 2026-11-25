//go:build !darwin && !linux

package store

// fsTypeName is not read on this platform; no warning is given.
func fsTypeName(string) string { return "" }
