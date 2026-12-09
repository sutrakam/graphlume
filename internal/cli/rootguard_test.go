package cli

import (
	"strings"
	"testing"
)

// TestRefuseRoot: a command run as root would leave ~/.graphlume and the
// index owned by root, so the next run as the user fails on permissions.
// Root is refused unless --allow-root is given; version, help and
// completion write nothing and stay allowed.
func TestRefuseRoot(t *testing.T) {
	parallelTest(t)
	if err := refuseRoot(0, "sam", false, "graphlume init"); err == nil || !strings.Contains(err.Error(), "sam") || !strings.Contains(err.Error(), "--allow-root") {
		t.Fatalf("root with SUDO_USER: got %v", err)
	}
	if err := refuseRoot(0, "", false, "graphlume init"); err == nil || !strings.Contains(err.Error(), "--allow-root") {
		t.Fatalf("root without SUDO_USER: got %v", err)
	}
	if err := refuseRoot(0, "", true, "graphlume init"); err != nil {
		t.Fatal(err)
	}
	if err := refuseRoot(501, "", false, "graphlume init"); err != nil {
		t.Fatal(err)
	}
	for _, exempt := range []string{"graphlume version", "graphlume help", "graphlume completion", "graphlume completion zsh", "graphlume"} {
		if err := refuseRoot(0, "", false, exempt); err != nil {
			t.Fatalf("%s: %v", exempt, err)
		}
	}
	if err := refuseRoot(0, "", false, "graphlume versions"); err == nil {
		t.Fatal("a command that only starts with an exempt name is not exempt")
	}
}

// TestAllowRootIsAGlobalFlag: --allow-root is accepted on every command.
func TestAllowRootIsAGlobalFlag(t *testing.T) {
	parallelTest(t)
	if NewRoot().PersistentFlags().Lookup("allow-root") == nil {
		t.Fatal("no persistent --allow-root flag")
	}
}
