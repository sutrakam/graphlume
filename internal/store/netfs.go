package store

import "strings"

// NetworkFileSystem reports whether dir is on a network file system, and
// which, so callers can warn before putting an index there.
//
// SQLite's WAL mode keeps an index in shared memory that only one host's
// processes see, and network file systems do not honour the locks it relies
// on. SQLite's own documentation lists both as causes of corruption. GraphLume
// still works there in principle, but two machines (or a container and its
// host) touching one index can corrupt it, so the user is told.
func NetworkFileSystem(dir string) (string, bool) {
	name := fsTypeName(dir)
	return name, isNetworkFSName(name)
}

// isNetworkFSName classifies a file system type name as the OS reports it.
func isNetworkFSName(name string) bool {
	switch strings.ToLower(name) {
	case "nfs", "nfs4", "smbfs", "smb", "smb2", "cifs", "afpfs", "webdav", "fuse.sshfs", "sshfs", "9p", "virtiofs", "unc", "remote":
		return true
	}
	return false
}

// FileSystemType names the file system dir is on, for diagnostics: the name
// the OS reports, a hexadecimal magic number Linux reports and GraphLume has
// no name for, or "" when it cannot be read.
func FileSystemType(dir string) string {
	return fsTypeLabel(dir)
}

// isUNCPath reports whether path names a Windows network share: \\host\share
// or \\?\UNC\host\share. Only the backslash forms count, so a POSIX path is
// never taken for one.
func isUNCPath(path string) bool {
	if !strings.HasPrefix(path, `\\`) && !strings.HasPrefix(path, "//") {
		return false
	}
	if rest, ok := strings.CutPrefix(path, `\\?\`); ok {
		return strings.HasPrefix(strings.ToUpper(rest), `UNC\`)
	}
	return !strings.HasPrefix(path, `\\.\`)
}
