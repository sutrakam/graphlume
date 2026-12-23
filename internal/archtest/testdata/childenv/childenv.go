// Package childenv plants a parent's whole environment handed to a child.
package childenv

import (
	"os"
	"os/exec"
)

type command struct{ Env []string }

var environ = os.Environ // want

func planted() {
	cmd := exec.Command("indexer")
	cmd.Env = os.Environ()                              // want
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local") // want
	_ = command{Env: os.Environ()}                      // want
	_ = environ
}

func clean() {
	cmd := exec.Command("indexer")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	_ = os.Getenv("HOME")
}
