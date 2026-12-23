//go:build windows

package janitor

import "io/fs"

// nonBlock is 0: Windows opens a file without the Unix FIFO wait.
const nonBlock = 0

// ownedByMe is true on Windows, whose temporary directory is per user.
func ownedByMe(fs.FileInfo) bool { return true }

// privateMode is true on Windows, which has no such mode bits; the per-user
// temporary directory's access list keeps others out.
func privateMode(fs.FileInfo) bool { return true }
