package cli

import (
	"strings"
	"testing"
)

// TestEveryProfileFlagRejectsUnknownProfile: init, setup, install and serve
// refuse an unknown --profile the same way, before writing anything.
func TestEveryProfileFlagRejectsUnknownProfile(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	for _, args := range [][]string{
		{"init", "--profile", "bogus"},
		{"setup", "--profile", "bogus", "--dry-run"},
		{"install", "--profile", "bogus", "--dry-run"},
		{"serve", "--profile", "bogus"},
	} {
		out, err := run(t, root, args...)
		if err == nil || !strings.Contains(err.Error(), `--profile "bogus"`) {
			t.Errorf("%v: want the unknown profile refused, got %v\n%s", args, err, out)
		}
	}
	if out, err := run(t, root, "init", "--profile", "compact"); err != nil {
		t.Errorf("init --profile compact: %v\n%s", err, out)
	}
}
