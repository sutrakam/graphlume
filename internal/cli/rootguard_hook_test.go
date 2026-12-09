package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/hookledger"
	"github.com/satyendrakumarsingh/graphlume/internal/tee"
)

// asRoot makes the process look like it runs as root for one test.
func asRoot(t *testing.T) {
	t.Helper()
	was := effectiveUID
	effectiveUID = func() int { return 0 }
	t.Cleanup(func() { effectiveUID = was })
}

// TestHookWritesNothingAsRoot: the hook commands skip the root's pre-run, so
// they apply the root guard themselves. A hook must never fail the user's
// tool call, so as root it does not refuse: it records nothing and keeps no
// log, leaving no root-owned file in the project.
func TestHookWritesNothingAsRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no root user on Windows")
	}
	asRoot(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, IndexDir), 0o750); err != nil {
		t.Fatal(err)
	}
	ledger := filepath.Join(root, IndexDir, hookledger.File)
	focus := `{"session_id":"s1","cwd":"` + root + `","hook_event_name":"PostToolUse","tool_name":"mcp__graphlume__explore",
	  "tool_input":{"name":"Charge"},"tool_response":{"structuredContent":{"items":[{"path":"billing/charge.go","line":120}]}}}`

	if _, errOut, err := runHook(t, root, strings.NewReader(focus), "hook", "post-tool"); err != nil || errOut != "" {
		t.Fatalf("post-tool as root failed: %v %q", err, errOut)
	}
	if _, errOut, err := runHook(t, root, strings.NewReader(preToolEvent(t, root, "Bash", map[string]any{"command": "git diff"})), "hook", "pre-tool"); err != nil || errOut != "" {
		t.Fatalf("pre-tool as root failed: %v %q", err, errOut)
	}
	out, _, _ := runHook(t, root, strings.NewReader(""), "hook", "wrap", "--always-tee", "--", "sh", "-c", "echo hello-from-wrap; exit 3")
	if !strings.Contains(out, "hello-from-wrap") {
		t.Fatalf("wrap as root must still run the command: %q", out)
	}
	for _, p := range []string{ledger, filepath.Join(root, filepath.FromSlash(tee.Dir))} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("a hook run as root wrote %s: %v", p, err)
		}
	}

	// With --allow-root the hook records as it does for any user.
	if _, _, err := runHook(t, root, strings.NewReader(focus), "--allow-root", "hook", "post-tool"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ledger); err != nil {
		t.Fatalf("post-tool with --allow-root recorded nothing: %v", err)
	}
}
