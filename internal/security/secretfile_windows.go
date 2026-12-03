//go:build windows

package security

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func checkSecretOwnership(path string, _ os.FileInfo) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("its access list cannot be read: %w", err)
	}
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("the current user cannot be read: %w", err)
	}
	return checkSecretSDDL(sd.String(), tu.User.Sid.String())
}
