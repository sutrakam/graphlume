//go:build !darwin

package indexer

import "runtime"

// hostArch is the CPU the machine has; off macOS it is the one this binary
// was built for.
func hostArch() string { return runtime.GOARCH }
