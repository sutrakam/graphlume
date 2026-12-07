//go:build unix

package fs

import (
	"os"
	"syscall"
)

// openReadFlag opens for reading with O_NONBLOCK: a FIFO or device returns at
// once instead of blocking until a writer appears. O_NONBLOCK has no effect on
// reads of a regular file or a directory.
const openReadFlag = os.O_RDONLY | syscall.O_NONBLOCK
