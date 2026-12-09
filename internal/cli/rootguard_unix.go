//go:build !windows

package cli

import "os"

// effectiveUID is the process's effective user id; a variable so tests can stand in for root.
var effectiveUID = os.Geteuid
