//go:build windows

package sharedstore

import "os"

// checkOwner has no owner to read on Windows; the store lives in the user's
// profile, which other users cannot write.
func checkOwner(string, os.FileInfo) error { return nil }

// foreignOrReadOnly: a read-only attribute is the only signal there is.
func foreignOrReadOnly(_ string, fi os.FileInfo) bool { return fi.Mode().Perm()&0o200 == 0 }
