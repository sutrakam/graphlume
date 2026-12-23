//go:build !windows

package security

import "os"

// handleLongName is Windows-only: elsewhere a file has no short name, and the
// resolved path ValidatePath returned is already the one opened.
func handleLongName(*os.File) (string, bool) { return "", false }
