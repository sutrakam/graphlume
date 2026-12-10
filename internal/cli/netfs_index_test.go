package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// TestNetworkFSIndexMovedLocal: on a network file system the index lives under
// ~/.cache/graphlume/idx/<hash(root)>/ unless storage.allow_network_fs is set.
func TestNetworkFSIndexMovedLocal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := t.TempDir()

	prev, prevAllow := networkFSDetector, allowNetworkFS
	t.Cleanup(func() { networkFSDetector, allowNetworkFS = prev, prevAllow })
	networkFSDetector = func(string) (string, bool) { return "nfs", true }
	allowNetworkFS = func() bool { return false }

	got := projectIndexPath(root)
	want := filepath.Join(home, ".cache", "graphlume", "idx")
	if !strings.HasPrefix(got, want+string(filepath.Separator)) || filepath.Base(got) != IndexFile {
		t.Fatalf("network index at %s, want under %s", got, want)
	}
	if got != projectIndexPath(root) {
		t.Errorf("index path is not stable for one root")
	}
	if other := projectIndexPath(t.TempDir()); other == got {
		t.Errorf("two roots share index %s", got)
	}

	allowNetworkFS = func() bool { return true }
	if got := projectIndexPath(root); got != filepath.Join(root, IndexDir, IndexFile) {
		t.Errorf("allow_network_fs: index at %s, want in the checkout", got)
	}

	allowNetworkFS = func() bool { return false }
	networkFSDetector = func(string) (string, bool) { return "ext4", false }
	if got := projectIndexPath(root); got != filepath.Join(root, IndexDir, IndexFile) {
		t.Errorf("local fs: index at %s, want in the checkout", got)
	}
}

func TestAllowNetworkFSKeyParses(t *testing.T) {
	if !(config.StorageUserConfig{AllowNetworkFS: true}).AllowNetworkFS {
		t.Fatal("AllowNetworkFS not settable")
	}
}
