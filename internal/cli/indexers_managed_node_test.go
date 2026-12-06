package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

// noNodeTSRepo is a TypeScript project on a machine with no Node.js: PATH
// holds an empty directory, and toolchains go to a temp dir.
func noNodeTSRepo(t *testing.T) string {
	t.Helper()
	if !indexer.ManagedNodeAvailable() {
		t.Skip("no managed Node for this platform")
	}
	root := isolate(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv(indexer.ToolchainDirEnv, t.TempDir())
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"x","version":"1.0.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.ts"), []byte("export const a = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

// With no Node at all, --managed-node must fetch GraphLume's Node before the
// indexers that need it are planned; otherwise they stay "node is not
// installed" and nothing is ever downloaded. In a test the fetch is refused
// by the network guard, which proves it was attempted.
func TestIndexersInstallManagedNodeFetchesNodeWhenNoneIsInstalled(t *testing.T) {
	root := noNodeTSRepo(t)
	t.Setenv(download.OfflineEnv, "")
	t.Setenv(download.TestNetworkEnv, "")
	out, _ := run(t, root, "indexers", "install", "--yes", "--managed-node")
	if !strings.Contains(out, "Node.js was not installed") || !strings.Contains(out, "tried to reach the network") {
		t.Fatalf("Node.js download was not attempted:\n%s", out)
	}
}

// Offline, the same run downloads nothing and says it is because of
// GRAPHLUME_OFFLINE, not merely that node is missing.
func TestIndexersInstallManagedNodeOfflineSaysWhy(t *testing.T) {
	root := noNodeTSRepo(t)
	t.Setenv(download.OfflineEnv, "1")
	out, _ := run(t, root, "indexers", "install", "--yes", "--managed-node")
	if !strings.Contains(out, download.OfflineEnv) {
		t.Fatalf("offline reason missing:\n%s", out)
	}
}
