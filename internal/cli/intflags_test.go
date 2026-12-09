package cli

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// TestEveryIntFlagIsClassified: every integer flag of every command other
// than --limit (checkLimitFlags) has a minimum in intFlagMinimum, so a new
// count or depth flag cannot take a negative value unnoticed.
func TestEveryIntFlagIsClassified(t *testing.T) {
	parallelTest(t)
	seen := map[string]bool{}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		c.LocalFlags().VisitAll(func(f *pflag.Flag) {
			if !isIntFlag(f) || f.Name == "limit" {
				return
			}
			key := c.CommandPath() + " --" + f.Name
			seen[key] = true
			if _, ok := intFlagMinimum[key]; !ok {
				t.Errorf("%s is not in intFlagMinimum: give it its smallest valid value, or intFlagOwnRange", key)
			}
		})
		for _, s := range c.Commands() {
			walk(s)
		}
	}
	walk(NewRoot())
	for key := range intFlagMinimum {
		if !seen[key] {
			t.Errorf("intFlagMinimum lists %s, which no command defines", key)
		}
	}
}

// TestIntFlagsBelowMinimumAreRefused: the sweep's cases, each refused before
// the command runs, and values at the minimum still accepted.
func TestIntFlagsBelowMinimumAreRefused(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	for _, args := range [][]string{
		{"logs", "-n", "0"},
		{"logs", "-n", "-3"},
		{"impact", "--base", "HEAD", "--depth", "-1"},
		{"impact", "--base", "HEAD", "--max-seeds", "-1"},
		{"owners", "x", "--depth", "-1"},
		{"context", "x", "--max-files", "-1"},
		{"compile", "x", "--max-scope", "-1"},
		{"pack", "--max-file-kb", "-1"},
		{"docs", "--max-depth", "-1"},
		{"report", "pr", "--max-rows", "-1"},
		{"lesson", "report", "--top", "-1"},
		{"rename", "a", "b", "--max-sites", "-1"},
		{"hook", "wrap", "--max-tokens", "-1", "--", "true"},
		{"prompt", "x", "--max-tokens", "-1"},
	} {
		out, err := run(t, root, args...)
		if err == nil || !strings.Contains(err.Error(), "--") || !strings.Contains(err.Error(), "invalid argument") {
			t.Errorf("%v: want an invalid-argument error, got %v\n%s", args, err, out)
		}
	}
	// At the minimum the rule lets the command run (its own errors aside).
	for _, args := range [][]string{
		{"logs", "-n", "1"},
		{"lesson", "report", "--top", "0"},
	} {
		if out, err := run(t, root, args...); err != nil {
			t.Errorf("%v: %v\n%s", args, err, out)
		}
	}
}
