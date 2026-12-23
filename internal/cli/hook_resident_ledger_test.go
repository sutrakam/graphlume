package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/hookrouter"
)

// decisionShape is what a hook answer does, without its text: passthrough,
// deny, narrowed (the input changed) or note (context added, the call runs).
func decisionShape(t *testing.T, answer []byte) string {
	t.Helper()
	if len(answer) == 0 {
		return "passthrough"
	}
	var out hookrouter.Output
	if err := json.Unmarshal(answer, &out); err != nil {
		t.Fatalf("answer %s: %v", answer, err)
	}
	switch {
	case out.Hook.Decision == "deny":
		return "deny"
	case out.Hook.Input != nil:
		return "narrowed"
	default:
		return "note"
	}
}

// The resident form of the hook (the hook_pre_tool tool) and the process form
// (`graphlume hook pre-tool`) give one sequence of decisions for one sequence
// of tool calls. The resident form used to keep no ledger rows, so it narrowed
// every whole-file Read of a long file and never armed the Write interlock.
func TestResidentHookKeepsTheLedgerTheCommandHookKeeps(t *testing.T) {
	parallelTest(t)
	r := newInterlockRepo(t)
	abs := filepath.Join(r.root, "big.go")
	ctx := context.WithValue(context.Background(), hookTimesKey{}, hookTimes{input: time.Minute, wall: time.Minute, decide: time.Minute, record: time.Minute})

	type call struct {
		tool  string
		input map[string]any
		// ran is the Read's input as Claude Code ran it, for the PostToolUse
		// recorder: nil for a call that is not a Read, or one the test takes
		// from the hook's answer (a narrowed Read).
		read bool
	}
	calls := []call{
		{tool: "Read", input: map[string]any{"file_path": abs}, read: true},                  // narrowed
		{tool: "Write", input: map[string]any{"file_path": "big.go", "content": "x"}},        // the interlock denies
		{tool: "Write", input: map[string]any{"file_path": abs, "content": "x"}},             // asked again: a note
		{tool: "Read", input: map[string]any{"file_path": abs}, read: true},                  // the second whole-file Read passes
		{tool: "Write", input: map[string]any{"file_path": abs, "content": "x"}},             // read whole: nothing to say
		{tool: "Read", input: map[string]any{"file_path": abs, "offset": 1, "limit": 5}},     // ranged: passes
		{tool: "Bash", input: map[string]any{"command": "ls"}},                               // passes
		{tool: "Read", input: map[string]any{"file_path": filepath.Join(r.root, "none.go")}}, // unknown file: passes
	}
	play := func(sess string, decide func(hookrouter.Input) []byte) []string {
		r.sess = sess
		var got []string
		for _, c := range calls {
			in := hookrouter.Input{SessionID: sess, CWD: r.root, ToolName: c.tool, ToolInput: c.input}
			answer := decide(in)
			got = append(got, c.tool+":"+decisionShape(t, answer))
			if !c.read {
				continue
			}
			ran := c.input
			if len(answer) > 0 {
				var out hookrouter.Output
				if err := json.Unmarshal(answer, &out); err == nil && out.Hook.Input != nil {
					ran = out.Hook.Input
				}
			}
			r.post(ran)
		}
		return got
	}

	process := play("process", func(in hookrouter.Input) []byte {
		answer, done := preToolFromInput(ctx, r.g, in, time.Now().Add(time.Minute))
		done()
		return answer
	})
	resident := play("resident", func(in hookrouter.Input) []byte {
		return residentPreTool(ctx, r.g, in, nil, r.root)
	})

	want := []string{"Read:narrowed", "Write:deny", "Write:note", "Read:passthrough", "Write:passthrough", "Read:passthrough", "Bash:passthrough", "Read:passthrough"}
	for i := range want {
		if process[i] != want[i] {
			t.Errorf("process form, call %d: %s, want %s", i+1, process[i], want[i])
		}
		if resident[i] != process[i] {
			t.Errorf("call %d: the resident form decided %s, the process form %s", i+1, resident[i], process[i])
		}
	}
}
