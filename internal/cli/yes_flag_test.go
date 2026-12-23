package cli

import (
	"testing"

	"github.com/spf13/cobra"
)

func findSub(t *testing.T, root *cobra.Command, path ...string) *cobra.Command {
	t.Helper()
	cmd, _, err := root.Find(path)
	if err != nil || cmd == nil || cmd == root {
		t.Fatalf("command %v not found: %v", path, err)
	}
	return cmd
}

// TestYesFlagEverywhere: every command that prompts (or could, in a script)
// accepts --yes/-y for "do not prompt".
func TestYesFlagEverywhere(t *testing.T) {
	root := NewRoot()
	for _, path := range [][]string{
		{"init"}, {"setup"}, {"clean"}, {"uninstall"},
		{"indexers", "install"}, {"indexers", "fix"}, {"semantic", "enable"}, {"workspace", "prune"},
	} {
		cmd := findSub(t, root, path...)
		f := cmd.Flags().Lookup("yes")
		if f == nil {
			t.Errorf("%v: no --yes flag", path)
			continue
		}
		if f.Shorthand != "y" {
			t.Errorf("%v: --yes has shorthand %q, want y", path, f.Shorthand)
		}
	}
}

// TestForceIsDeprecatedAliasOnCleanAndUninstall: --force there still means
// "no prompt" for one release, but is hidden and deprecated.
func TestForceIsDeprecatedAliasOnCleanAndUninstall(t *testing.T) {
	root := NewRoot()
	for _, path := range [][]string{{"clean"}, {"uninstall"}} {
		f := findSub(t, root, path...).Flags().Lookup("force")
		if f == nil || f.Deprecated == "" || !f.Hidden {
			t.Errorf("%v: --force should be a hidden, deprecated alias", path)
		}
	}
}

func TestCleanYesSkipsConfirmation(t *testing.T) {
	root := t.TempDir()
	if out, err := run(t, root, "clean", "--agents", "--yes"); err != nil {
		t.Fatalf("clean --yes: %v\n%s", err, out)
	}
}
