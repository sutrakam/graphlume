//go:build !unix && !windows

package security

import "os"

func checkSecretOwnership(string, os.FileInfo) error {
	return nil
}
