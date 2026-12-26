package cli

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/hookrouter"
	"github.com/sutrakam/graphlume/internal/repeats"
)

// agentEnv is how Claude Code names itself to what it runs:
// "claude-code_2-1-358_harness".
const agentEnv = "AI_AGENT"

// replacesOutput is the first Claude Code version seen to pass on a Bash
// result a PostToolUse hook changed. Some earlier ones ignore the change, and
// a saving would then be counted that was not made.
var replacesOutput = [3]int{2, 1, 355}

// acceptsOutput reports whether the client named by agent takes a changed
// result. One that does not say its version is not taken to.
func acceptsOutput(agent string) bool {
	v, ok := strings.CutPrefix(agent, "claude-code_")
	if !ok {
		return false
	}
	v, _, _ = strings.Cut(v, "_")
	parts := strings.Split(v, "-")
	if len(parts) < len(replacesOutput) {
		return false
	}
	for i, least := range replacesOutput {
		n, err := strconv.Atoi(parts[i])
		if err != nil || n < least {
			return false
		}
		if n > least {
			return true
		}
	}
	return true
}

// repeatsLeftOut reports whether repeated output is left out in the project
// at root by this client. In enrich mode every result stays as it was.
func repeatsLeftOut(root string) bool {
	if !acceptsOutput(os.Getenv(agentEnv)) {
		return false
	}
	cfg, err := hookrouter.LoadConfig(root)
	return err == nil && cfg.RepeatGuard && cfg.HookMode != hookrouter.ModeEnrich
}

// repeatAnswer is a Bash result without the lines the agent was already
// shown, nil to leave it as it is.
func repeatAnswer(ctx context.Context, root string, in hookrouter.PostInput, now time.Time) []byte {
	command, _ := in.ToolInput["command"].(string)
	var fields map[string]json.RawMessage
	var res struct {
		Stdout      string `json:"stdout"`
		Interrupted bool   `json:"interrupted"`
		IsImage     bool   `json:"isImage"`
		Persisted   string `json:"persistedOutputPath"`
	}
	if command == "" || json.Unmarshal(in.ToolResponse, &res) != nil || json.Unmarshal(in.ToolResponse, &fields) != nil {
		return nil
	}
	// Of an output too long to show, Claude Code shows the first 2 KB and
	// names a file: the agent has not seen it.
	if res.Interrupted || res.IsImage || res.Persisted != "" || strings.Count(res.Stdout, "\n") < repeats.MinLines-1 || !repeatsLeftOut(root) {
		return nil
	}
	shown, saved := res.Stdout, 0
	repeats.Update(ctx, in.SessionID, now, func(m *repeats.Memory) bool {
		shown, saved = m.Fold(command, res.Stdout, now)
		return true
	})
	wrapped := hookrouter.RunsWrapper(command)
	if saved < 0 {
		hookledger.NoteEvent(ctx, root, hookledger.Event{Time: now, Source: hookledger.SourceRepeat, Shown: int64(-saved), Wrapped: wrapped})
	}
	if saved <= 0 {
		return nil
	}
	text, err := json.Marshal(shown)
	if err != nil {
		return nil
	}
	fields["stdout"] = text
	response, err := json.Marshal(fields)
	if err != nil {
		return nil
	}
	out, err := (&hookrouter.PostOutput{Hook: hookrouter.PostSpecific{Event: hookrouter.PostEvent, Output: response}}).Encode()
	if err != nil {
		return nil
	}
	hookledger.NoteEvent(ctx, root, hookledger.Event{Time: now, Source: hookledger.SourceRepeat, Raw: int64(len(res.Stdout)), Shown: int64(len(shown)), Wrapped: wrapped})
	return out
}
