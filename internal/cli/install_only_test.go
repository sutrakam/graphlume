package cli

import (
	"strings"
	"testing"
)

// TestInstallOnlyRejectsUnknownClient: --only naming no supported client is
// an error that lists the clients, not a silent "No coding agent was
// detected".
func TestInstallOnlyRejectsUnknownClient(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	out, err := run(t, root, "install", "--only", "bogus", "--dry-run")
	if err == nil || !strings.Contains(err.Error(), `unknown client "bogus"`) || !strings.Contains(err.Error(), "Cursor") {
		t.Errorf("install --only bogus: %v\n%s", err, out)
	}
	if strings.Contains(out, "No coding agent was detected") {
		t.Errorf("an unknown client was reported as not detected:\n%s", out)
	}
	if out, err := run(t, root, "setup", "--client", "bogus", "--dry-run"); err == nil {
		t.Errorf("setup --client bogus was accepted:\n%s", out)
	}
	// A known name, in any of the spellings matchClient takes, still works.
	for _, name := range []string{"cursor", "claude-code", "Claude Code"} {
		if out, err := run(t, root, "install", "--only", name, "--dry-run"); err != nil {
			t.Errorf("install --only %s: %v\n%s", name, err, out)
		}
	}
}
