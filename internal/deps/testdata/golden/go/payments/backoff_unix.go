//go:build unix

package payments

// Backoff is how long to wait before retry n.
func Backoff(n int) int { return n * n }
