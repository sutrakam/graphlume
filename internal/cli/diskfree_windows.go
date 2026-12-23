//go:build windows

package cli

import "golang.org/x/sys/windows"

// diskFreeBytes is the space the current user can still use on the volume
// holding dir.
func diskFreeBytes(dir string) (uint64, error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var avail, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &total, &free); err != nil {
		return 0, err
	}
	return avail, nil
}
