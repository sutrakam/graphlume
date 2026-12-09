//go:build !windows

package cli

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A project-scoped MCP config is a file of the repository. Committed as a
// link to /dev/zero, install, clean and cleanup read it until memory ran out;
// it is now refused as not a regular file.
func TestReadClientConfigBoundsProjectFiles(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	path := filepath.Join(root, ".mcp.json")
	if err := os.Symlink("/dev/zero", path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	c := mcpClient{Name: "Claude Code " + projectScopedSuffix, Path: path}
	if !isProjectScoped(c, root) {
		t.Fatal("test client is not project-scoped")
	}
	done := make(chan error, 1)
	go func() {
		_, err := readClientConfig(c, root)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("readClientConfig read a link to /dev/zero")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("readClientConfig kept reading a link to /dev/zero")
	}
}
