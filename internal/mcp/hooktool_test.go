package mcp

import (
	"context"
	"testing"
)

func TestHookInputDropsUnsubstitutedValues(t *testing.T) {
	in := hookInputFrom(map[string]any{
		"tool_name": "Read", "cwd": "/r", "session_id": "s",
		"file_path": "a.go", "pattern": "${tool_input.pattern}", "offset": "10", "limit": "",
	})
	if in.ToolName != "Read" || in.CWD != "/r" || in.SessionID != "s" {
		t.Errorf("header %+v", in)
	}
	if in.ToolInput["file_path"] != "a.go" {
		t.Errorf("file_path %v", in.ToolInput["file_path"])
	}
	if _, ok := in.ToolInput["pattern"]; ok {
		t.Error("an unsubstituted ${...} value was kept")
	}
	if _, ok := in.ToolInput["limit"]; ok {
		t.Error("an empty value was kept")
	}
	if in.ToolInput["offset"] != float64(10) {
		t.Errorf("offset %v (%T), want float64 10 as JSON decoding gives", in.ToolInput["offset"], in.ToolInput["offset"])
	}
}

func TestHookToolAnswersWithTheDecision(t *testing.T) {
	h := hookToolHandler(func(_ context.Context, in HookInput) []byte {
		if in.ToolName == "Read" {
			return []byte(`{"hookSpecificOutput":{"hookEventName":"PreToolUse"}}`)
		}
		return nil
	})
	res, err := h(context.Background(), map[string]any{"tool_name": "Read"})
	if err != nil || res != `{"hookSpecificOutput":{"hookEventName":"PreToolUse"}}` {
		t.Errorf("%q %v", res, err)
	}
	if res, _ := h(context.Background(), map[string]any{"tool_name": "Bash"}); res != "" {
		t.Errorf("pass-through answered %q, want empty", res)
	}
}

func TestHookToolSkipsTheEditCheck(t *testing.T) {
	if !answersBeforeRefresh(hookToolName) {
		t.Error("hook_pre_tool would wait for the edit check")
	}
}
