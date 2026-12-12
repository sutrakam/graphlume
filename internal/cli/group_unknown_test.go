package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// executeSplit runs the command line as Execute does, with its own writers.
func executeSplit(args []string, stdout, stderr *bytes.Buffer) int {
	root := NewRoot()
	root.SetOut(stdout)
	root.SetErr(stderr)
	return executeRootArgs(context.Background(), root, args, stdout, stderr)
}

// groupCommands lists every command that has subcommands and runs nothing of
// its own, by path below the root ("hook", "indexers", ...).
func groupCommands(t *testing.T) []string {
	t.Helper()
	var groups []string
	var walk func(path string, c *cobra.Command)
	walk = func(path string, c *cobra.Command) {
		for _, k := range c.Commands() {
			p := strings.TrimSpace(path + " " + k.Name())
			if k.HasSubCommands() && answersOnlyAsAGroup(k) {
				groups = append(groups, p)
			}
			walk(p, k)
		}
	}
	walk("", NewRoot())
	if len(groups) == 0 {
		t.Fatal("found no group commands")
	}
	return groups
}

// answersOnlyAsAGroup reports whether c's own run is the group answer
// answerGroupsUnderJSON gave it.
func answersOnlyAsAGroup(c *cobra.Command) bool {
	_, ok := c.Annotations[groupOnlyAnnotation]
	return ok
}

// TestAnUnknownSubcommandOfAGroupFails (audit 14a): `graphlume hook nosuchcmd`
// printed the group's help on stdout and exited 0, so a hook registered under
// a subcommand an older binary lacks ran silently as a no-op. An unknown
// subcommand of every group now fails with a usage exit code, nothing on
// stdout, and the error on stderr.
func TestAnUnknownSubcommandOfAGroupFails(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	groups := groupCommands(t)
	found := false
	for _, g := range groups {
		if g == "hook" {
			found = true
		}
		t.Run(strings.ReplaceAll(g, " ", "_"), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{"--project", root}, strings.Fields(g)...)
			code := executeSplit(append(args, "nosuchcmd"), &stdout, &stderr)
			if code != exitCodeUsage {
				t.Errorf("exit code %d, want %d", code, exitCodeUsage)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout is not empty:\n%s", stdout.String())
			}
			if !strings.Contains(stderr.String(), `unknown command "nosuchcmd" for "graphlume `+g+`"`) {
				t.Errorf("stderr does not name the unknown command:\n%s", stderr.String())
			}
		})
	}
	if !found {
		t.Errorf("hook is not among the groups: %v", groups)
	}
}

// TestAGroupWithNoArgumentsStillPrintsItsHelp: the group itself, and its
// --help, are still answered with help on stdout and exit 0.
func TestAGroupWithNoArgumentsStillPrintsItsHelp(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	for _, args := range [][]string{{"hook"}, {"hook", "--help"}, {"help", "hook"}} {
		var stdout, stderr bytes.Buffer
		code := executeSplit(append([]string{"--project", root}, args...), &stdout, &stderr)
		if code != 0 {
			t.Errorf("%v: exit code %d\n%s", args, code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "pre-tool") || !strings.Contains(stdout.String(), "freshness") {
			t.Errorf("%v: no help listing the subcommands:\n%s", args, stdout.String())
		}
	}
}
