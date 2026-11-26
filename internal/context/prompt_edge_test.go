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

// The fast path looks a capitalised verb up as a name ("Handle"), never a
// lower-case action verb ("fix"), and keeps code-shaped identifiers first.
func TestFastLookupNames(t *testing.T) {
	got := fastLookupNames("fix the Handle function in svc for parse_config", ParseTask("fix the Handle function in svc for parse_config"))
	want := map[string]bool{"Handle": true, "function": true, "svc": true, "parse_config": true}
	if len(got) == 0 || got[0] != "parse_config" {
		t.Fatalf("identifiers must come first: %v", got)
	}
	for _, n := range got {
		if n == "fix" || n == "the" {
			t.Fatalf("%q must not be looked up as a name: %v", n, got)
		}
		delete(want, n)
	}
	if len(want) > 0 {
		t.Fatalf("missing names %v from %v", want, got)
	}
}
