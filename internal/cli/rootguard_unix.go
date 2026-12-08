//go:build !windows

package cli

import "os"

// effectiveUID is the process's effective user id.
func effectiveUID() int { return os.Geteuid() }
