package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/compile"
	"github.com/sutrakam/graphlume/internal/config"
	devctx "github.com/sutrakam/graphlume/internal/context"
)

// An unreadable GRAPHLUME_PROMPT_GROUNDING in the server's environment no
// longer stops the server from starting; the prompt tool refuses instead.
func TestPromptToolRefusesAnUnreadableGroundingEnv(t *testing.T) {
	parallelTest(t)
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
	parallelTest(t)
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

// With contract: true, a grounded prompt also returns a compact task
// contract: the task as its intent and the grounded definitions as its
// scope, in the shape `graphlume verify --contract` reads. Without it, or
// when nothing was grounded, there is none.
func TestPromptEmitsACompactContractForVerify(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	srv := newHandoffServer(t)
	srv.deps.Config.PromptGrounding.Enabled = true
	srv.deps.Config.PromptGrounding.TimeoutMS = 2000
	if err := os.MkdirAll(filepath.Join(srv.deps.Config.RepoRoot, "svc"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srv.deps.Config.RepoRoot, "svc", "flow.go"), []byte("package svc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv.siblingEdits = func(context.Context, string) acquiregit.SiblingEdits { return acquiregit.SiblingEdits{} }

	task := "refactor orphanHelper to take a context"
	_, resp, err := srv.runPromptGrounding(ctx, nil, promptArgs{Task: task, Mode: string(devctx.PromptModeAlways), Contract: true})
	if err != nil || resp == nil {
		t.Fatalf("prompt: %v", err)
	}
	c := resp.Contract
	if c == nil {
		t.Fatalf("no contract on a grounded prompt that asked for one: %+v", resp)
	}
	if c.Intent != task {
		t.Errorf("intent = %q, want the task verbatim", c.Intent)
	}
	var scoped bool
	for _, s := range c.Scope {
		if s.Path == "svc/flow.go" && s.Symbol == "orphanHelper" && s.Why != "" {
			scoped = true
		}
	}
	if !scoped {
		t.Errorf("scope = %+v, want orphanHelper in svc/flow.go with a reason", c.Scope)
	}
	if len(c.BlastRadius) != 0 || len(c.Tests) != 0 || len(c.Unknowns) == 0 {
		t.Errorf("a compact contract claims no blast radius or tests and says so: %+v", c)
	}
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var back compile.Contract
	if err := json.Unmarshal(raw, &back); err != nil || back.Intent != task || len(back.Scope) != len(c.Scope) {
		t.Fatalf("the contract does not round-trip as compile.Contract: %v", err)
	}

	_, resp, err = srv.runPromptGrounding(ctx, nil, promptArgs{Task: task, Mode: string(devctx.PromptModeAlways)})
	if err != nil || resp.Contract != nil {
		t.Errorf("a contract was returned without being asked for (err %v)", err)
	}
}
