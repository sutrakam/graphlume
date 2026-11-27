//go:build windows

package security

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// unixOwnership says this build checks a policy file by its Windows owner
// and access list instead.
const unixOwnership = false

// PolicyPath is where the administrator's policy file lives on this system:
// %ProgramData%\GraphLume\policy.json.
func PolicyPath() string {
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	return filepath.Join(base, "GraphLume", "policy.json")
}

// checkOwnership accepts a policy file owned by Administrators, SYSTEM or
// TrustedInstaller whose access list lets no one else write it.
func checkOwnership(path string, _ os.FileInfo) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	return checkSDDL(sd.String())
}
