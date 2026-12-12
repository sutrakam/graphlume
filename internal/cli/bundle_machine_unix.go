//go:build darwin || linux

package cli

import "syscall"

// machineLimits reads the open-file limit and the free space on dir's disk.
func machineLimits(dir string) (openFiles *bundleRlimit, freeBytes uint64, ok bool) {
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err == nil {
		openFiles = &bundleRlimit{Soft: rl.Cur, Hard: rl.Max}
	}
	if free, err := diskFreeBytes(dir); err == nil {
		freeBytes, ok = free, true
	}
	return openFiles, freeBytes, ok
}
