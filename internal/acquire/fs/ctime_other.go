//go:build !linux && !darwin && !windows

package fs

import iofs "io/fs"

// changeTimeUnix reports that this platform gives no inode change time
// through a directory listing. Windows reads change times per directory
// (ctime_windows.go). The walk then relies on size and modification time
// alone; trust.go states what that leaves uncovered.
func changeTimeUnix(iofs.FileInfo) (int64, bool) { return 0, false }
