package cli

import (
	"errors"
	"testing"

	"github.com/spf13/cobra"
)

// CLI end-to-end M1: 30 commands ignored extra positional arguments
// ('index extra-arg-1' exited 0). Every runnable command now declares what
// it takes, and one that takes nothing refuses a stray argument (exit 2).
func TestEveryCommandDeclaresItsArguments(t *testing.T) {
	parallelTest(t)
	root := NewRoot()
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if c != root && c.Args == nil && (c.RunE != nil || c.Run != nil) {
			t.Errorf("%s accepts any positional argument", c.CommandPath())
		}
		for _, k := range c.Commands() {
			walk(k)
		}
	}
	walk(root)
}

func TestStrayArgumentsAreUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"index", "extra-arg-1"}, {"status", "x"}, {"version", "x"}, {"languages", "x"}, {"hooks", "status", "x"},
	} {
		out, err := runRoot(t, append([]string{"--project", t.TempDir()}, args...)...)
		var ec *ExitCodeError
		if err == nil || (errors.As(err, &ec) && ec.Code != exitCodeUsage) {
			t.Errorf("%v: err=%v, want a usage error\n%s", args, err, out)
		}
	}
}
