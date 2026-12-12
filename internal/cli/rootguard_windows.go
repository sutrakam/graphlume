//go:build windows

package cli

// effectiveUID is never root on Windows, which has no root user: the guard
// in refuseRoot does not apply there.
var effectiveUID = func() int { return -1 }
