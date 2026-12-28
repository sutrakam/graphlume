package regression

import (
	"fmt"
	"os"
	"testing"

	"github.com/sutrakam/graphlume/internal/cli"
	"github.com/sutrakam/graphlume/internal/testhome"
)

// TestMain runs the package with a throwaway HOME: `graphlume init` registers
// the project under ~/.graphlume.
//
// With GRAPHLUME_GATE_CHILD set the binary is graphlume itself, so a test can
// measure a command as its own process and speak to `serve` over a pipe
// without building the program again.
func TestMain(m *testing.M) {
	if os.Getenv(childEnv) != "" {
		cmd := cli.NewRoot()
		cmd.SetArgs(os.Args[1:])
		if err := cmd.Execute(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(testhome.Run(m))
}

const childEnv = "GRAPHLUME_GATE_CHILD"
