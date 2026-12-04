//go:build windows

package store

import (
	"golang.org/x/sys/windows"
)

// dirReadOnly reports whether dir is on a read-only volume. Directory ACLs
// are not checked: SQLite on Windows does not need to create -shm next to a
// read-only database the way it does on Unix.
func dirReadOnly(dir string) bool {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return false
	}
	vol := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(p, &vol[0], uint32(len(vol))); err != nil { //nolint:gosec // G115: vol is MAX_PATH+1 (261) elements, made above
		return false
	}
	var flags uint32
	if err := windows.GetVolumeInformation(&vol[0], nil, 0, nil, nil, &flags, nil, 0); err != nil {
		return false
	}
	return flags&windows.FILE_READ_ONLY_VOLUME != 0
}
