//go:build !windows

package indexer

import (
	"os"
	"runtime"
	"syscall"
)

// peakRSS reads the child's peak resident set size: bytes on macOS,
// kilobytes on Linux.
func peakRSS(ps *os.ProcessState) int64 {
	if ps == nil {
		return 0
	}
	ru, ok := ps.SysUsage().(*syscall.Rusage)
	if !ok || ru == nil {
		return 0
	}
	if runtime.GOOS == "darwin" {
		return int64(ru.Maxrss)
	}
	return int64(ru.Maxrss) * 1024
}
