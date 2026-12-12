//go:build !darwin

package cli

// runningTranslated reports whether this process runs translated from
// another architecture; only macOS translates.
func runningTranslated() bool { return false }
