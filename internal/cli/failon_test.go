package cli

import (
	"bytes"
	"context"
	"errors"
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
		if !old.Hidden || old.Deprecated == "" {
			t.Errorf("%s: --%s should be a hidden, deprecated alias of --fail-on", gc.path, gc.legacy)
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

// TestFailOnCheckKeepsReadOnlyMode: on docs, migrate and licenses --check is a
// mode (compare instead of write), not a gate. It stays visible, and no
// --fail-on value turns it off: "none" keeps the dry check and only stops a
// difference from failing the run.
func TestFailOnCheckKeepsReadOnlyMode(t *testing.T) {
	for _, gc := range []struct{ path, level string }{
		{"docs", "drift"},
		{"migrate", "pending"},
		{"licenses", "drift"},
	} {
		cmd := findCmd(t, NewRoot(), gc.path)
		check := cmd.Flags().Lookup("check")
		if check == nil || check.Hidden || check.Deprecated != "" {
			t.Errorf("%s: --check should stay a visible flag of its own: %+v", gc.path, check)
			continue
		}
		if err := cmd.Flags().Set("fail-on", gc.level); err != nil || check.Value.String() != "true" || gateOff(cmd) {
			t.Errorf("%s: --fail-on %s should select --check with the gate on (err=%v)", gc.path, gc.level, err)
		}
		if err := cmd.Flags().Set("fail-on", "none"); err != nil || check.Value.String() != "true" {
			t.Errorf("%s: --fail-on none must not turn the read-only --check off (err=%v, check=%s)", gc.path, err, check.Value)
		}
		if !gateOff(cmd) {
			t.Errorf("%s: --fail-on none should turn the gate off", gc.path)
		}
		if got := softenGate(cmd, exitVerdict(errors.New("drifted"))); got != nil {
			t.Errorf("%s: --fail-on none should report a verdict without failing, got %v", gc.path, got)
		}
		if got := softenGate(cmd, errors.New("read failed")); got == nil {
			t.Errorf("%s: --fail-on none must not hide an operational failure", gc.path)
		}
	}
}

// TestDeprecationNoticeGoesToStderr: every deprecated alias (a gate's old
// flag, a renamed flag) prints one notice naming the new flag, and it goes to
// stderr, never into stdout where it would break a --json document.
func TestDeprecationNoticeGoesToStderr(t *testing.T) {
	root := NewRoot()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs([]string{"--project", t.TempDir(), "--json", "doctor", "--strict"})
	_ = root.ExecuteContext(context.Background())
	if strings.Contains(out.String(), "deprecated") {
		t.Errorf("the deprecation notice landed on stdout:\n%s", out.String())
	}
	if !strings.Contains(errb.String(), "--strict has been deprecated") || !strings.Contains(errb.String(), "--fail-on warn") {
		t.Errorf("stderr does not carry the deprecation notice naming --fail-on warn:\n%s", errb.String())
	}
}
