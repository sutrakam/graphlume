//go:build !windows

package cli

import (
	"os/exec"
	"syscall"
)

const noFollow = syscall.O_NOFOLLOW

// detach starts c in its own session: closing the terminal (SIGHUP) does not
// reach it.
func detach(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// lowerPriority makes the enricher yield the CPU to the user's own work.
func lowerPriority() { _ = syscall.Setpriority(syscall.PRIO_PROCESS, 0, 10) }
