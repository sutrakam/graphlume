package store

import "syscall"

// Linux reports a magic number, not a name; these are the network ones
// (linux/magic.h), named as isNetworkFSName expects.
var linuxFSMagic = map[int64]string{
	0x6969:     "nfs",
	0x517B:     "smb",
	0xFE534D42: "smb2",
	0xFF534D42: "cifs",
	0x01021997: "9p",
	0x6A656A63: "virtiofs",
}

// fsTypeName is the file system type Linux reports for dir, or "" when it is
// not a network one GraphLume knows or cannot be read. FUSE is left out: it
// is as often local (an encrypted home) as remote (sshfs).
func fsTypeName(dir string) string {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return ""
	}
	return linuxFSMagic[int64(st.Type)] //nolint:unconvert // Type's width differs by architecture
}
