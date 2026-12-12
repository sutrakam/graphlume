//go:build !windows

package cli

import (
	"os/exec"
	"syscall"
)

// detach starts c in its own session: closing the terminal (SIGHUP) does not
// reach it.
func detach(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
