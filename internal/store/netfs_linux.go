package store

import (
	"fmt"
	"syscall"
)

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

// linuxLocalFSMagic names the common local file systems, for diagnostics.
var linuxLocalFSMagic = map[int64]string{
	0xEF53:     "ext4",
	0x58465342: "xfs",
	0x9123683E: "btrfs",
	0x01021994: "tmpfs",
	0x794C7630: "overlay",
	0x2FC12FC1: "zfs",
	0x65735546: "fuse",
}

// fsTypeLabel names the file system Linux reports for dir, or gives its
// magic number in hexadecimal when GraphLume has no name for it.
func fsTypeLabel(dir string) string {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return ""
	}
	magic := int64(st.Type) //nolint:unconvert // Type's width differs by architecture
	if n, ok := linuxFSMagic[magic]; ok {
		return n
	}
	if n, ok := linuxLocalFSMagic[magic]; ok {
		return n
	}
	return fmt.Sprintf("0x%x", magic)
}
