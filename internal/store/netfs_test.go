package store

import "testing"

func TestNetworkFileSystemNames(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"nfs": true, "smbfs": true, "cifs": true, "afpfs": true, "9p": true,
		"apfs": false, "ext4": false, "": false, "fuse": false,
	} {
		if got := isNetworkFSName(name); got != want {
			t.Errorf("isNetworkFSName(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestALocalTempDirIsNotNetwork: the machine running the tests keeps its
// temporary directory on a local disk.
func TestALocalTempDirIsNotNetwork(t *testing.T) {
	t.Parallel()
	if name, net := NetworkFileSystem(t.TempDir()); net {
		t.Errorf("temp dir reported as network file system %q", name)
	}
}
