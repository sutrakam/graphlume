//go:build !windows

package cli

import (
	"os"
	"os/signal"
	"syscall"
)

// notifyReload delivers SIGHUP, the reload request, on ch.
func notifyReload(ch chan<- os.Signal) { signal.Notify(ch, syscall.SIGHUP) }

// sendReload asks pid to reload.
func sendReload(pid int) error { return syscall.Kill(pid, syscall.SIGHUP) }

const reloadSupported = true

// terminateProcess asks pid to finish, as Ctrl-C would. A seam for tests.
var terminateProcess = func(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) }
