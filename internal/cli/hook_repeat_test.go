package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/hookledger"
)

func TestAcceptsOutput(t *testing.T) {
	for agent, want := range map[string]bool{
		"claude-code_2-1-355_harness": true, "claude-code_2-1-358": true, "claude-code_2-2-0_agent": true, "claude-code_3-0-0": true,
		"claude-code_2-1-354_harness": false, "claude-code_1-9-999": false, "claude-code": false, "claude-code_2-1": false, "claude-code_x-y-z": false, "other_9-9-9": false, "": false,
	} {
		if acceptsOutput(agent) != want {
			t.Errorf("%q: want %v", agent, want)
		}
	}
}

func TestRepeatedShellOutputIsLeftOut(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	must(t, os.MkdirAll(filepath.Join(root, ".graphlume"), 0o700))
	t.Setenv(agentEnv, "claude-code_2-1-355_harness")
	var src strings.Builder
	for i := range 60 {
		fmt.Fprintf(&src, "\tstep(%d, \"<a line & no other>\")\n", i)
	}
	text, now := src.String(), time.Now()
	call := func(session, tool string, input, response map[string]any) string {
		t.Helper()
		ev, err := json.Marshal(map[string]any{"session_id": session, "cwd": root, "tool_name": tool, "tool_input": input, "tool_response": response})
		must(t, err)
		now = now.Add(time.Second)
		return string(postTool(context.Background(), &Global{}, strings.NewReader(string(ev)), now))
	}
	bash := func(session, cmd string, more map[string]any) string {
		res := map[string]any{"stdout": text, "stderr": "warn", "interrupted": false, "isImage": false, "noOutputExpected": false}
		for k, v := range more {
			res[k] = v
		}
		return call(session, "Bash", map[string]any{"command": cmd}, res)
	}
	call("s", "Read", map[string]any{"file_path": "a.go"}, map[string]any{"type": "text", "file": map[string]any{"content": text}})
	// The same lines through the shell, in the shape the tool gave its result.
	var got struct {
		Hook struct {
			Event  string         `json:"hookEventName"`
			Output map[string]any `json:"updatedToolOutput"`
		} `json:"hookSpecificOutput"`
	}
	out := bash("s", "sed -n 1,60p a.go | cat", nil)
	must(t, json.Unmarshal([]byte(out), &got))
	shown, _ := got.Hook.Output["stdout"].(string)
	if got.Hook.Event != "PostToolUse" || len(got.Hook.Output) != 5 || got.Hook.Output["stderr"] != "warn" || got.Hook.Output["noOutputExpected"] != false ||
		!strings.Contains(shown, "left out 58 lines") || !strings.Contains(shown, "step(0, \"<a line & no other>\")") || strings.Contains(shown, "step(30,") {
		t.Fatalf("%s", out)
	}
	if out := bash("s", "sed -n 1,60p a.go | cat", nil); out != "" {
		t.Errorf("run again it was not answered whole: %s", out)
	}
	for name, out := range map[string]string{
		"another agent":      bash("other", "cat a.go", nil),
		"an image":           bash("s", "cat a", map[string]any{"isImage": true}),
		"interrupted":        bash("s", "cat b", map[string]any{"interrupted": true}),
		"shown only in part": bash("s", "cat c", map[string]any{"persistedOutputPath": "/x"}),
		"a shape not known":  call("s", "Bash", map[string]any{"command": "cat d"}, map[string]any{"output": text}),
		"a short result":     bash("s", "cat e", map[string]any{"stdout": "ok\n"}),
	} {
		if out != "" {
			t.Errorf("%s: %s", name, out)
		}
	}
	t.Setenv(agentEnv, "claude-code_2-1-200_harness")
	if out := bash("s", "cat f", nil); out != "" {
		t.Errorf("an older client: %s", out)
	}
	t.Setenv(agentEnv, "claude-code_2-1-355_harness")
	cfg := filepath.Join(root, ".graphlume", "pipeline.toml")
	must(t, os.WriteFile(cfg, []byte("repeat_guard_enabled = false\n"), 0o600))
	if out := bash("s", "cat g", nil); out != "" {
		t.Errorf("turned off: %s", out)
	}
	must(t, os.Remove(cfg))

	// One left out, one shown again: the page and gain count both.
	rep, err := newSavingsSource(root).report(context.Background(), 7)
	must(t, err)
	r := rep.(savingsReport)
	if r.Repeats.Events != 1 || r.Repeats.Raw != int64(len(text)) || r.Repeats.Compressed != int64(len(shown)+len(text)) || r.TotalSaved != r.Repeats.Saved || len(r.Recent) != 2 {
		t.Errorf("%+v\n%+v", r.Repeats, r.Recent)
	}
	// The same through the wrapper, whose own row has what was printed.
	bash("w", "graphlume hook wrap -- make a", nil)
	bash("w", "graphlume hook wrap -- make b", nil)
	bash("w", "make c", nil)
	events := ledgerEvents(context.Background(), root, time.Unix(0, 0))
	if n := len(events); n != 4 || !events[2].Wrapped || events[3].Wrapped {
		t.Errorf("%+v", events)
	}
	// A Read keeps which text the file had.
	must(t, os.WriteFile(filepath.Join(root, "a.go"), []byte(text), 0o600))
	call("s", "Read", map[string]any{"file_path": "a.go"}, map[string]any{"type": "text", "file": map[string]any{"content": text}})
	if reads := ledgerReads(context.Background(), root, time.Unix(0, 0)); len(reads) != 2 || reads[0].FileHash != "" || reads[1].FileHash != hookledger.Hash(text) {
		t.Errorf("%+v", reads)
	}
	if h, _ := os.ReadFile(hookledger.Path(root)); strings.Contains(string(h), "step(") {
		t.Error("the ledger holds output")
	}
	if text, err := run(t, root, "gain"); err != nil || !strings.Contains(text, "repeated output left out") {
		t.Errorf("%v\n%s", err, text)
	}
}
