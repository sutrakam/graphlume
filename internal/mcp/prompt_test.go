package mcp

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
)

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
