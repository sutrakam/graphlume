//go:build windows

package fs

import (
	"errors"
	iofs "io/fs"

	"golang.org/x/sys/windows"
)

// changeTimeUnix: a FileInfo from a directory listing carries no change time
// on Windows; dirChangeTimes reads them for a whole directory instead.
func changeTimeUnix(iofs.FileInfo) (int64, bool) { return 0, false }

// dirChangeTimes reads every entry's change time in dir with one handle and
// one call per 64 KiB of listing, instead of opening each file. A failure
// returns nil and the walk falls back to size and modification time.
//
// NTFS lets a program with write access set ChangeTime
// (SetFileInformationByHandle, FileBasicInfo), unlike a Unix ctime; trust.go
// states the consequence.
func dirChangeTimes(dir string) map[string]int64 {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return nil
	}
	h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil
	}
	defer func() { _ = windows.CloseHandle(h) }()
	out := map[string]int64{}
	buf := make([]byte, 64*1024)
	class := uint32(windows.FileIdBothDirectoryRestartInfo)
	for {
		err := windows.GetFileInformationByHandleEx(h, class, &buf[0], uint32(len(buf))) //nolint:gosec // G115: buf is the 64 KiB buffer made above
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return out
		}
		if err != nil {
			return nil
		}
		parseDirInfo(buf, out)
		class = windows.FileIdBothDirectoryInfo
	}
}
