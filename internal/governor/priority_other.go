//go:build !darwin && !linux && !windows

package governor

import "syscall"

// LowerPriority makes this process yield the CPU to the user's own work
// (nice 10). It cannot be undone; call it only in a process that does
// background work and nothing else (never in `serve`). Failures are ignored.
func LowerPriority() { _ = syscall.Setpriority(syscall.PRIO_PROCESS, 0, backgroundNice) }
