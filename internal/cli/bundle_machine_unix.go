//go:build darwin || linux

package cli

import "syscall"

// machineLimits reads the open-file limit and the free space on dir's disk.
func machineLimits(dir string) (openFiles *bundleRlimit, freeBytes uint64, ok bool) {
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err == nil {
		openFiles = &bundleRlimit{Soft: rl.Cur, Hard: rl.Max}
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err == nil {
		freeBytes = st.Bavail * uint64(st.Bsize) //nolint:gosec,unconvert // G115: a block size is positive; its width differs by OS
		ok = true
	}
	return openFiles, freeBytes, ok
}
