//go:build !unix

package parse

import "time"

var cpuStart = time.Now()

// processCPU is the time gone by, where the processor's own is not at hand.
func processCPU() time.Duration { return time.Since(cpuStart) }
