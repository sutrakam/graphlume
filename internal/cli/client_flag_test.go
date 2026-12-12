package cli

import (
	"strings"
	"testing"
)

// TestClientFlagOnAllThree: install, setup and init take --client to pick the
// clients to configure; install's --only and init's --ide stay as deprecated
// aliases.
func TestClientFlagOnAllThree(t *testing.T) {
	isolateHome(t)
	root := isolate(t)

	for _, cmdName := range []string{"install", "setup", "init"} {
		out, err := run(t, root, cmdName, "--client", "bogus", "--dry-run")
		if cmdName == "init" {
			out, err = run(t, root, cmdName, "--client", "bogus")
		}
		if err == nil || !strings.Contains(err.Error(), `unknown client "bogus"`) {
			t.Errorf("%s --client bogus: want the unknown-client error, got %v\n%s", cmdName, err, out)
		}
	}

	if out, err := run(t, root, "install", "--client", "cursor", "--dry-run"); err != nil {
		t.Errorf("install --client cursor: %v\n%s", err, out)
	}

	// The old spelling still works and says what replaced it.
	out, err := run(t, root, "install", "--only", "cursor", "--dry-run")
	if err != nil || !strings.Contains(out, "use --client") {
		t.Errorf("install --only cursor: want a deprecation naming --client, got %v\n%s", err, out)
	}
	// The new name wins when both are given.
	if out, err := run(t, root, "install", "--only", "bogus", "--client", "cursor", "--dry-run"); err != nil {
		t.Errorf("install --only bogus --client cursor: --client must win: %v\n%s", err, out)
	}
	out, err = run(t, root, "init", "--ide", "vim")
	if err == nil || !strings.Contains(err.Error(), "--client") {
		t.Errorf("init --ide vim: the error should point at --client, got %v\n%s", err, out)
	}
}
