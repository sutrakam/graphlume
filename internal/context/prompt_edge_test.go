package context

import (
	"context"
	"testing"
	"time"
)

// The CLI grounds with FastColdStart (internal/cli/prompt.go) and the MCP
// tool without it. A prompt that names an indexed class or method in plain
// words ("fix the Transaction class", "fix save") is grounded by the
// assembler path but comes back "no_matches" on the fast path: ParseTask
// keeps a single capitalised or lower-case word as a low-weight term, not an
// identifier, and the fast path joins every term, verbs included, into one
// search that must match all of them. This test exposes that; see the edge
// findings.
func TestEdgeFastGroundingFindsPlainNamedDefinitions(t *testing.T) {
	reg, g, runID := paymentFixture(t)
	for _, prompt := range []string{
		"fix the Transaction class",
		"fix NotificationService",
		"change TransactionRepository save",
	} {
		base := PromptOptions{RawPrompt: prompt, Enabled: true, Mode: PromptModeAlways, MaxTokens: 800, Timeout: 2 * time.Second}
		slow, err := GroundPrompt(context.Background(), nil, reg, g, runID, base)
		if err != nil {
			t.Fatal(err)
		}
		fastOpts := base
		fastOpts.FastColdStart = true
		fast, err := GroundPrompt(context.Background(), nil, reg, g, runID, fastOpts)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%q: assembler=%s (%d symbols), fast=%s (%d symbols)", prompt, slow.Reason, len(slow.Symbols), fast.Reason, len(fast.Symbols))
		if slow.Grounded && !fast.Grounded {
			t.Errorf("%q: the MCP path grounds it (%d candidates) but the CLI's fast path says %q",
				prompt, len(slow.Symbols), fast.Reason)
		}
	}
}
