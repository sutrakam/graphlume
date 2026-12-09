package cli

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// findCmd walks the command tree by path, e.g. "indexers list".
func findCmd(t *testing.T, root *cobra.Command, path string) *cobra.Command {
	t.Helper()
	c, _, err := root.Find(strings.Fields(path))
	if err != nil || c == nil || c == root {
		t.Fatalf("command %q not found: %v", path, err)
	}
	return c
}

// TestFailOnEverywhere: every gate command takes --fail-on <level>, and the
// older gate flags stay as hidden aliases that drive the same value.
func TestFailOnEverywhere(t *testing.T) {
	root := NewRoot()
	gates := []struct{ path, level, legacy string }{
		{"bench", "regression", "fail-on-regression"},
		{"ci check", "violations", "fail-on-violations"},
		{"doctor", "warn", "strict"},
		{"indexers list", "not-ready", "strict"},
		{"verify", "leads", "fail-on-leads"},
		{"docs", "drift", "check"},
		{"migrate", "pending", "check"},
		{"licenses", "drift", "check"},
		{"arch", "", ""},
		{"blindspots", "", ""},
	}
	for _, gc := range gates {
		cmd := findCmd(t, root, gc.path)
		if cmd.Flags().Lookup("fail-on") == nil {
			t.Errorf("%s: no --fail-on flag", gc.path)
			continue
		}
		if gc.legacy == "" {
			continue
		}
		old := cmd.Flags().Lookup(gc.legacy)
		if old == nil {
			t.Errorf("%s: legacy --%s is gone", gc.path, gc.legacy)
			continue
		}
		if !old.Hidden {
			t.Errorf("%s: --%s should be a hidden alias of --fail-on", gc.path, gc.legacy)
		}
		// New name sets the old value; "none" clears it; junk is a usage error.
		if err := cmd.Flags().Set("fail-on", gc.level); err != nil {
			t.Errorf("%s: --fail-on %s: %v", gc.path, gc.level, err)
		}
		if old.Value.String() != "true" {
			t.Errorf("%s: --fail-on %s did not set --%s", gc.path, gc.level, gc.legacy)
		}
		if err := cmd.Flags().Set("fail-on", "none"); err != nil || old.Value.String() != "false" {
			t.Errorf("%s: --fail-on none should clear --%s (err=%v)", gc.path, gc.legacy, err)
		}
		err := cmd.Flags().Set("fail-on", "bogus")
		if err == nil || !strings.Contains(err.Error(), gc.level) {
			t.Errorf("%s: --fail-on bogus should be refused naming %q, got %v", gc.path, gc.level, err)
		}
	}
}
