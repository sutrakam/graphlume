//go:build windows

package store

import (
	"path/filepath"
	"syscall"
	"unsafe"
)

// driveRemote is GetDriveType's DRIVE_REMOTE.
const driveRemote = 4

var procGetDriveType = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDriveTypeW")

// fsTypeName is "unc" for a UNC path and "remote" for a drive GetDriveType
// reports as DRIVE_REMOTE (a mapped network drive); "" otherwise.
func fsTypeName(dir string) string {
	if isUNCPath(dir) {
		return "unc"
	}
	vol := filepath.VolumeName(dir)
	if vol == "" {
		return ""
	}
	root, err := syscall.UTF16PtrFromString(vol + `\`)
	if err != nil {
		return ""
	}
	if t, _, _ := procGetDriveType.Call(uintptr(unsafe.Pointer(root))); t == driveRemote {
		return "remote"
	}
	return ""
}

// fsTypeLabel is fsTypeName: Windows reports no finer name here.
func fsTypeLabel(dir string) string { return fsTypeName(dir) }
