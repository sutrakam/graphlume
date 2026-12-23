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

// TestUNCPathIsNetwork: a Windows UNC path names a share, whatever drive type
// the volume reports.
func TestUNCPathIsNetwork(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]bool{
		`\\srv\share\repo`:    true,
		`//srv/share/repo`:    true,
		`\\?\UNC\srv\share\x`: true,
		`C:\work\repo`:        false,
		`\\?\C:\work\repo`:    false,
		`/home/u/repo`:        false,
		``:                    false,
	} {
		if got := isUNCPath(path); got != want {
			t.Errorf("isUNCPath(%q) = %v, want %v", path, got, want)
		}
	}
	for _, name := range []string{"unc", "remote"} {
		if !isNetworkFSName(name) {
			t.Errorf("isNetworkFSName(%q) = false, want true", name)
		}
	}
}
