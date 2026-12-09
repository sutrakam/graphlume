package store

import (
	"strings"
	"syscall"
)

// fsTypeName is the file system type macOS reports for dir ("apfs", "nfs",
// "smbfs", ...), or "" when it cannot be read.
func fsTypeName(dir string) string {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return ""
	}
	b := make([]byte, 0, len(st.Fstypename))
	for _, c := range st.Fstypename {
		if c == 0 {
			break
		}
		b = append(b, byte(c)) //nolint:gosec // G115: Fstypename holds ASCII bytes stored as int8
	}
	return strings.TrimSpace(string(b))
}

// fsTypeLabel is fsTypeName: macOS reports every file system by name.
func fsTypeLabel(dir string) string { return fsTypeName(dir) }
