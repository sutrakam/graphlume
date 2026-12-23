package mcp

import (
	"strings"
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

// The project and root arguments are on every tool, so tools/list pays for
// their descriptions once per tool. At 359 and 225 bytes they were 4.7 KB of
// the default profile's 25 KB.
func TestSharedArgDescriptionsStayShort(t *testing.T) {
	for name, d := range map[string]string{"project": projectArgDescription, "root": rootArgDescription, "root (confined)": rootArgConfinedDescription} {
		if len(d) > 120 {
			t.Errorf("%s description is %d bytes, want at most 120: %q", name, len(d), d)
		}
		if !strings.Contains(d, "Omit") {
			t.Errorf("%s description must say the argument can be omitted: %q", name, d)
		}
	}
}
