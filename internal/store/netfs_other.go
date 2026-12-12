//go:build !darwin && !linux && !windows

package store

// fsTypeName is not read on this platform; no warning is given.
func fsTypeName(string) string { return "" }

// fsTypeLabel is not read on this platform.
func fsTypeLabel(string) string { return "" }
