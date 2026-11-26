//go:build windows

package cli

import (
	"errors"
	"os"
)

// notifyReload does nothing: Windows has no SIGHUP to deliver.
func notifyReload(chan<- os.Signal) {}

func sendReload(int) error {
	return errors.New("reload is not available on Windows; restart the server")
}

const reloadSupported = false
