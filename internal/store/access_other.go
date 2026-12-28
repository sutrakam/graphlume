//go:build !unix

package store

// access has no counterpart here that does not open the file, so an error
// keeps the text the system gave it.
func access(string, uint32) error { return nil }
