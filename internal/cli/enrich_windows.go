//go:build windows

package cli

import (
	"os/exec"
	"syscall"
)

const noFollow = 0

// detach starts c in its own process group with no console, so closing the
// terminal does not end it.
func detach(c *exec.Cmd) {
	const detachedProcess = 0x00000008
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | detachedProcess}
}

func lowerPriority() {}
