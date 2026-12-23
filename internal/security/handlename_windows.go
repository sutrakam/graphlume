//go:build windows

package security

import (
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

// handleLongName returns the normalised long path of an open file, as the
// file system names it: a short-name component (SECRET~1.ENV) comes back as
// its long name (secrets.env), so sensitivity is classified on the file that
// was actually opened rather than on the spelling used to open it.
func handleLongName(f *os.File) (string, bool) {
	// GetFinalPathNameByHandle flags: FILE_NAME_NORMALIZED | VOLUME_NAME_DOS,
	// both zero, spelled out because x/sys/windows does not name them.
	const fileNameNormalized, volumeNameDOS = 0x0, 0x0
	h := windows.Handle(f.Fd())
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), fileNameNormalized|volumeNameDOS)
		if err != nil || n == 0 {
			return "", false
		}
		if int(n) < len(buf) {
			p := windows.UTF16ToString(buf[:n])
			switch {
			case strings.HasPrefix(p, `\\?\UNC\`):
				p = `\\` + p[len(`\\?\UNC\`):]
			case strings.HasPrefix(p, `\\?\`):
				p = p[len(`\\?\`):]
			}
			return p, true
		}
		buf = make([]uint16, n)
	}
}
