//go:build !windows

package cli

import "golang.org/x/sys/unix"

// diskFreeBytes is the space a non-privileged writer can still use on the
// file system holding dir.
func diskFreeBytes(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil //nolint:gosec,unconvert // both are non-negative; the field types differ by GOOS
}
