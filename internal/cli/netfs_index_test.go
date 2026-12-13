package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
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

// TestNetworkFSInitThenIndex: on a network file system (Docker for Mac's
// virtiofs bind mounts among them) init creates the index where every later
// command looks for it, under ~/.cache/graphlume/idx/, and index then runs.
// Before the fix init wrote <root>/.graphlume/index.db and never created the
// cache directory, so index failed with "take the index lock: ... no such
// file or directory".
func TestNetworkFSInitThenIndex(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n\nfunc A() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	prev, prevAllow := networkFSDetector, allowNetworkFS
	t.Cleanup(func() { networkFSDetector, allowNetworkFS = prev, prevAllow })
	networkFSDetector = func(string) (string, bool) { return "virtiofs", true }
	allowNetworkFS = func() bool { return false }

	for _, step := range []string{"init", "index"} {
		if out, err := run(t, root, step); err != nil {
			t.Fatalf("%s: %v\n%s", step, err, out)
		}
	}
	want := projectIndexPath(root)
	if !strings.HasPrefix(want, filepath.Join(home, ".cache", "graphlume", "idx")+string(filepath.Separator)) {
		t.Fatalf("index path %s is not the local cache", want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("index not at %s: %v", want, err)
	}
	if _, err := os.Stat(filepath.Join(root, IndexDir, IndexFile)); err == nil {
		t.Errorf("init also wrote an index on the network file system")
	}
}
