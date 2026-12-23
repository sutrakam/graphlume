//go:build !darwin && !linux

package cli

// machineLimits is not read on this platform.
func machineLimits(string) (*bundleRlimit, uint64, bool) { return nil, 0, false }
