package mcp

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
)

// An unreadable GRAPHLUME_PROMPT_GROUNDING in the server's environment no
// longer stops the server from starting; the prompt tool refuses instead.
func TestPromptToolRefusesAnUnreadableGroundingEnv(t *testing.T) {
	bad := `GRAPHLUME_PROMPT_GROUNDING="maybe": want 1, 0, true, false, on, off, yes or no`
	fs := newFullServer(t, seedChain, func(d *Deps) { d.Config.PromptGrounding.EnvError = bad })
	res := callTool(t, fs.sess, "prompt", map[string]any{"task": "fix the leaf"})
	if !res.IsError || !strings.Contains(resultText(res), "maybe") {
		t.Fatalf("prompt answered over an unreadable switch:\n%s", resultText(res))
	}
	if res := callTool(t, fs.sess, "callers", map[string]any{"name": "leaf"}); res.IsError {
		t.Fatalf("callers failed over a grounding typo:\n%s", resultText(res))
	}
}

// Grounding is off by default, so the agent that calls `prompt` on a default
// setup is told it is off and how the user turns it on, not just "disabled".
func TestPromptToolSaysHowToTurnGroundingOn(t *testing.T) {
	if config.Defaults().PromptGrounding.Enabled {
		t.Fatal("prompt grounding must be off by default")
	}
	got := fmtPromptNotGrounded(devctx.PromptSpec{Reason: "disabled"})
	for _, want := range []string{"disabled", "prompt_grounding.enabled", config.PromptGroundingEnv + "=1"} {
		if !strings.Contains(got, want) {
			t.Errorf("disabled summary %q does not mention %q", got, want)
		}
	}
	if got := fmtPromptNotGrounded(devctx.PromptSpec{Reason: "no_matches"}); !strings.Contains(got, "no_matches") {
		t.Errorf("summary %q does not carry the reason", got)
	}
}
