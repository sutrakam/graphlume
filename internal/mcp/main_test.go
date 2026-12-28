package mcp

import (
	"os"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/sharedstore"
)

// The registry withholds symbol text until a redactor is wired; the CLI does
// that in production, so the tests here do it too.
func TestMain(m *testing.M) {
	registry.SetSymbolTextRedactor(security.RedactSymbolText)
	// Set before m.Run, so no test reads it while it changes. The tests check
	// what the suggestions say, not the 100 ms bound itself.
	nearNameBudget = 10 * time.Second
	// The same for the other wall-clock limits: on a busy machine a 500 ms scan
	// or a 5 s git read ran out, and tests of what an answer holds failed on an
	// answer that rightly said it was cut short. A test of a limit running out
	// sets a short one on its own server.
	const ample = time.Minute
	defaultLexicalBudget, answerFreshBudget, depSignatureBudget = ample, ample, ample
	groundingTreeReadLimit, taintTreeReadLimit, editedBudget = ample, ample, ample
	workingDiffBudget, defaultHandoffGitBudget = ample, ample
	// No test writes to the locks of the person running it.
	locks, err := os.MkdirTemp("", "graphlume-locks")
	if err != nil {
		panic(err)
	}
	sharedstore.BaseDir = func() string { return locks }
	code := m.Run()
	_ = os.RemoveAll(locks)
	os.Exit(code)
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
