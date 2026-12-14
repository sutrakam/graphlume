package mcp

import (
	"os"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
)

// The registry withholds symbol text until a redactor is wired; the CLI does
// that in production, so the tests here do it too.
func TestMain(m *testing.M) {
	registry.SetSymbolTextRedactor(security.RedactSymbolText)
	// Set before m.Run, so no test reads it while it changes. The tests check
	// what the suggestions say, not the 100 ms bound itself.
	nearNameBudget = 10 * time.Second
	os.Exit(m.Run())
}

// parallelTest runs the test in parallel with the other parallel tests. It is
// the test's first statement (TestParallelTestsTouchNoProcessGlobalState): a
// test marked with it touches no process-global state. Parallel tests resume
// only after every sequential test has finished, so they overlap only one
// another.
func parallelTest(t *testing.T) {
	t.Helper()
	t.Parallel()
}
