//go:build !windows

package fs

// dirChangeTimes is Windows-only; elsewhere the FileInfo carries the change
// time (or the platform has none worth reading).
func dirChangeTimes(string) map[string]int64 { return nil }
