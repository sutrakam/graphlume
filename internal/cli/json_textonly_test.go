package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// TestTextOnlyCommandsRefuseJSON: the CLI audit ran every command with
// --json and found these printing text on stdout, which a script cannot
// parse. They now refuse --json as an invalid argument (exit 2, and under
// --json the refusal is printed as a JSON error document).
func TestTextOnlyCommandsRefuseJSON(t *testing.T) {
	for _, args := range [][]string{
		{"migrate"}, {"clean"}, {"uninstall"}, {"enrich", "wait"}, {"enrich", "stop"},
		{"hooks", "status"}, {"indexers", "fix"}, {"statusline", "install"},
		{"statusline", "remove"}, {"policy", "explain"},
	} {
		_, err := runRoot(t, append([]string{"--json", "--project", t.TempDir()}, args...)...)
		if err == nil || !errors.Is(err, errInvalidArgument) || !strings.Contains(err.Error(), "has no --json output") {
			t.Errorf("%v --json: err = %v, want the text-only refusal", args, err)
		}
	}
}

// TestTextOnlyMarkIsOnlyOnRunnableLeaves keeps the annotation
// honest: every marked command is a runnable leaf, and the set changes only
// on purpose.
func TestTextOnlyMarkIsOnlyOnRunnableLeaves(t *testing.T) {
	var walk func(c *cobra.Command)
	marked := 0
	walk = func(c *cobra.Command) {
		if c.Annotations[textOnlyOutput] == "true" {
			marked++
			if c.RunE == nil && c.Run == nil {
				t.Errorf("%s is marked text-only but runs nothing", c.CommandPath())
			}
		}
		for _, k := range c.Commands() {
			walk(k)
		}
	}
	walk(NewRoot())
	if marked != 10 {
		t.Errorf("%d commands marked text-only, want 10; update this test with the reason when the set changes", marked)
	}
}
