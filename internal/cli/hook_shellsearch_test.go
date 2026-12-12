package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// shellSearchAnswer runs the pre-tool hook for a shell command in root,
// without its time bounds, and returns the context it added ("" for none).
func shellSearchAnswer(t *testing.T, ctx context.Context, root, command string) string {
	t.Helper()
	out, errOut, err := runHookContext(t, ctx, root, strings.NewReader(preToolEvent(t, root, "Bash", map[string]any{"command": command})), "hook", "pre-tool")
	if err != nil || errOut != "" {
		t.Fatalf("%s: %v %q", command, err, errOut)
	}
	if out == "" {
		return ""
	}
	var a struct {
		Hook struct {
			Event    string         `json:"hookEventName"`
			Decision string         `json:"permissionDecision"`
			Reason   string         `json:"permissionDecisionReason"`
			Input    map[string]any `json:"updatedInput"`
			Context  string         `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &a); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if a.Hook.Event != "PreToolUse" || a.Hook.Decision != "" || a.Hook.Reason != "" || a.Hook.Input != nil {
		t.Fatalf("%s: the hook blocked or rewrote the command: %s", command, out)
	}
	return a.Hook.Context
}

// A grep or rg the agent runs through its shell for an indexed name gets the
// graph answer as added context; the command runs as written.
func TestPreToolShellSearchAddsTheGraphAnswer(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	for _, cmd := range []string{"rg ChargeCard", "grep -rn ChargeCard .", "grep -rn ChargeCard billing"} {
		got := shellSearchAnswer(t, hookUntimed(), root, cmd)
		for _, want := range []string{"billing/charge.go:4", "called at billing/refund.go:3 by RefundCard", "callers"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: lacks %q:\n%s", cmd, want, got)
			}
		}
	}
	for _, cmd := range []string{"grep -rn 'ChargeC.*' .", `rg "func ChargeCard"`, "rg 'ChargeCard|RefundCard'", "rg -i ChargeCard",
		"rg NothingCalledThis", "rg ChargeCard /etc", "rg ab"} {
		if got := shellSearchAnswer(t, hookUntimed(), root, cmd); got != "" {
			t.Errorf("%s: answered:\n%s", cmd, got)
		}
	}
}

// Outside an indexed project the hook adds nothing.
func TestPreToolShellSearchOutsideAnIndexDoesNothing(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	writeHookProject(t, dir)
	root := NewRoot()
	var out bytes.Buffer
	root.SetIn(strings.NewReader(preToolEvent(t, dir, "Bash", map[string]any{"command": "rg ChargeCard"})))
	root.SetOut(&out)
	root.SetArgs([]string{"hook", "pre-tool"})
	if err := root.ExecuteContext(hookUntimed()); err != nil || out.Len() != 0 {
		t.Errorf("%v %q", err, out.String())
	}
}

// Past the decision bound the search goes through with nothing added, and
// the hook still exits 0.
func TestPreToolShellSearchPastItsBound(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	ctx := context.WithValue(context.Background(), hookTimesKey{},
		hookTimes{input: time.Minute, wall: time.Minute, decide: time.Nanosecond, record: time.Minute})
	if got := shellSearchAnswer(t, ctx, root, "rg ChargeCard"); got != "" {
		t.Fatalf("a decision past its bound added context:\n%s", got)
	}
}
