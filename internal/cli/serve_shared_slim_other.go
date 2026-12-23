//go:build !unix

package cli

// slimRelay only puts the user's environment back here: a process cannot
// replace itself, and a child relay would cost a process more.
func slimRelay() { restoreRelayProcessEnv() }
