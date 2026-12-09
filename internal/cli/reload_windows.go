//go:build windows

package cli

import (
	"errors"
	"os"
)

// notifyReload does nothing: Windows has no SIGHUP to deliver.
func notifyReload(chan<- os.Signal) {}

func sendReload(int) error {
	return errors.New("reload is not available on Windows; edit the tokens file and the server reads it again within 5 seconds")
}

const reloadSupported = false

// terminateProcess ends pid. A seam for tests.
var terminateProcess = func(pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}
