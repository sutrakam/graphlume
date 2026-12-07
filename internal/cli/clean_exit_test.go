package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// An agent config clean cannot rewrite fails clean, as a project it cannot
// clean does: the error was only logged and clean exited 0 with GraphLume
// still registered.
func TestCleanAgentsFailsWhenAConfigCannotBeWritten(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory its owner cannot write to")
	}
	isolateHome(t)
	root := isolate(t)
	cursor := filepath.Join(root, ".cursor")
	writeFiles(t, root, map[string]string{".cursor/mcp.json": `{"mcpServers": {"graphlume": {"command": "graphlume"}}}`})
	if err := os.Chmod(cursor, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cursor, 0o700) })
	out, err := run(t, root, "clean", "--agents", "--force")
	if err == nil || !strings.Contains(err.Error(), "unregister agents") {
		t.Fatalf("clean --agents = %v, want a failure naming the agent step\n%s", err, out)
	}
}
