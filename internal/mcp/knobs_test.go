package mcp

import (
	"testing"
	"time"
)

// Each server carries its own bounds, set from the package defaults: a test
// that shortens one on its server leaves every other server as it was, so
// the tests that do can run in parallel.
func TestServerBoundsArePerServer(t *testing.T) {
	parallelTest(t)
	a, b := newHandoffServer(t), newHandoffServer(t)
	a.lexicalBudget, a.lexicalMaxMatches = time.Nanosecond, 1
	a.handoffGitBudget, a.toolTimeout = time.Nanosecond, time.Nanosecond
	if b.lexicalBudget != defaultLexicalBudget || b.lexicalMaxMatches != defaultLexicalMaxMatches ||
		b.handoffGitBudget != defaultHandoffGitBudget || b.toolTimeout != defaultToolTimeout {
		t.Fatalf("a second server's bounds moved with the first's: %v %d %v %v",
			b.lexicalBudget, b.lexicalMaxMatches, b.handoffGitBudget, b.toolTimeout)
	}
}
