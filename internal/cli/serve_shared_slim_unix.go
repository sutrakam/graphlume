//go:build unix

package cli

import (
	"os"
	"syscall"
)

// slimRelay replaces this process, same pid and the client's stdin and
// stdout, with this binary re-run under slimRelayEnv. When the re-run
// cannot happen the relay goes on as it is.
func slimRelay() {
	if _, ok := os.LookupEnv(sharedRelayEnv); ok {
		restoreRelayProcessEnv()
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	_ = syscall.Exec(exe, os.Args, slimRelayEnv(os.Environ())) //nolint:gosec // G204: this binary, with its own arguments
}
