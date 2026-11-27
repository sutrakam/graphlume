//go:build !unix && !windows

package security

import (
	"errors"
	"os"
)

// unixOwnership is false: this system has neither check.
const unixOwnership = false

// PolicyPath is empty: this system has no administrator policy location.
func PolicyPath() string { return "" }

// checkOwnership refuses every file: there is no way to tell here who can
// write it.
func checkOwnership(string, os.FileInfo) error {
	return errors.New("this system cannot check who may write the policy")
}
