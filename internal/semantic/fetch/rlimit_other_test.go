//go:build !unix

package fetch

import "errors"

// setFileLimit has no equivalent here; the tests that need it skip on this
// platform before starting a child.
func setFileLimit(uint64) error { return errors.New("no RLIMIT_FSIZE on this platform") }
