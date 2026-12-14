package mcp

import (
	"context"
	"slices"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

func TestHookInputDropsUnsubstitutedValues(t *testing.T) {
	parallelTest(t)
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
	parallelTest(t)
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
	parallelTest(t)
	if !answersBeforeRefresh(hookToolName) {
		t.Error("hook_pre_tool would wait for the edit check")
	}
}

// A token's scope is built from the base server's deps. The base answers the
// local Claude Code's hook; a scope, or an allow-list, that does not name
// hook_pre_tool must not offer it.
func TestHookToolFollowsTheScope(t *testing.T) {
	parallelTest(t)
	withHook := func(d *Deps) { d.HookPreTool = func(context.Context, HookInput) []byte { return nil } }
	base := newFullServer(t, seedChain, withHook).srv
	if !slices.Contains(base.Tools(), hookToolName) {
		t.Fatal("the base server does not offer hook_pre_tool")
	}
	for _, profile := range []config.MCPProfile{config.MCPFull, config.MCPStandard, config.MCPMinimal, config.MCPCompact} {
		scoped, err := base.ScopedAs(profile, nil, Permissions{Role: "viewer"})
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(scoped.Tools(), hookToolName) {
			t.Errorf("a %s scope offers hook_pre_tool", profile)
		}
	}
	narrowed, err := base.Scoped(config.MCPFull, []string{"search"})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(narrowed.Tools(), hookToolName) {
		t.Error("a scope narrowed to search offers hook_pre_tool")
	}
	allowList := newFullServer(t, seedChain, withHook, func(d *Deps) { d.AllowTools = []string{"search"} }).srv
	if slices.Contains(allowList.Tools(), hookToolName) {
		t.Error("an allow-list without hook_pre_tool offers it")
	}
	named, err := base.Scoped(config.MCPFull, []string{hookToolName})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(named.Tools(), hookToolName) {
		t.Error("a scope naming hook_pre_tool does not offer it")
	}
}
