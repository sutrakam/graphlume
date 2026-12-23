package indexer

import (
	"runtime"
	"syscall"
)

// hostArch is the CPU the machine has, which on a Mac can differ from the one
// this binary was built for: an amd64 GraphLume runs under Rosetta on Apple
// Silicon, and an arm64-only indexer release (scip-ruby ships no Intel Mac
// build) still runs there natively, as a process of its own.
func hostArch() string {
	if runtime.GOARCH == "arm64" {
		return "arm64"
	}
	if v, err := syscall.Sysctl("hw.optional.arm64"); err == nil && len(v) > 0 && v[0] == 1 {
		return "arm64"
	}
	return runtime.GOARCH
}
