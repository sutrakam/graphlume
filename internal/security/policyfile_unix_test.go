//go:build unix

package security

import "os"

// currentOwnerCheck is the Unix rule with this test's user standing in for
// root, since a test cannot create a file root owns.
func currentOwnerCheck(path string, fi os.FileInfo) error {
	return ownedBy(path, fi, uint32(os.Getuid()))
}
