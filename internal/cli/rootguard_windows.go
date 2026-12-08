//go:build windows

package cli

// effectiveUID is never root on Windows, which has no root user: the guard
// in refuseRoot does not apply there.
func effectiveUID() int { return -1 }
