package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
)

// hookToolName is the tool an mcp_tool PreToolUse hook calls.
const hookToolName = "hook_pre_tool"

// HookInput is what the hook passes; the same shape the command hook reads
// from stdin.
type HookInput = hookrouter.Input

// hookInputFrom maps the hook's flat input (each value a ${...} substitution)
// to the command hook's input. A value still reading ${...} (the field was
// absent) or empty is dropped; offset and limit become numbers, as JSON
// decoding of the command hook's stdin gives.
func hookInputFrom(args map[string]any) HookInput {
	str := func(k string) string {
		s, _ := args[k].(string)
		if strings.HasPrefix(s, "${") {
			return ""
		}
		return s
	}
	in := HookInput{ToolName: str("tool_name"), CWD: str("cwd"), SessionID: str("session_id"), ToolInput: map[string]any{}}
	for _, k := range []string{"file_path", "pattern", "path", "command"} {
		if v := str(k); v != "" {
			in.ToolInput[k] = v
		}
	}
	for _, k := range []string{"offset", "limit"} {
		if v := str(k); v != "" {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				in.ToolInput[k] = f
			}
		}
	}
	return in
}

// hookToolHandler turns a decision function into the tool's logic: the
// decision's JSON as text, or "" to let the call through.
func hookToolHandler(decide func(context.Context, HookInput) []byte) func(context.Context, map[string]any) (string, error) {
	return func(ctx context.Context, args map[string]any) (string, error) {
		return string(decide(ctx, hookInputFrom(args))), nil
	}
}

// registerHookTool adds hook_pre_tool when deps.HookPreTool is set. It is
// registered raw: no output schema, no edit check, no run bookkeeping.
//
// The profile does not decide it: the hook belongs to the Claude Code that
// starts the server, whatever profile it chose. An allow-list does, because
// it is the operator saying which tools a caller may have; one that leaves
// the hook out must not get it back through this side door.
func (s *Server) registerHookTool() {
	if s.deps.HookPreTool == nil {
		return
	}
	if len(s.deps.AllowTools) > 0 && !slices.Contains(s.deps.AllowTools, hookToolName) {
		return
	}
	logic := hookToolHandler(s.deps.HookPreTool)
	props := map[string]any{}
	for _, k := range []string{"tool_name", "cwd", "session_id", "file_path", "pattern", "path", "command", "offset", "limit"} {
		props[k] = map[string]any{"type": "string"}
	}
	t := &sdk.Tool{
		Name:        hookToolName,
		Description: "Internal: answers Claude Code's PreToolUse hook. Not for direct use.",
		InputSchema: map[string]any{"type": "object", "properties": props},
	}
	s.annotate(t)
	s.sdk.AddTool(t, func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		var args map[string]any
		if req.Params != nil && len(req.Params.Arguments) > 0 {
			_ = json.Unmarshal(req.Params.Arguments, &args)
		}
		text, err := logic(ctx, args)
		if err != nil {
			return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: err.Error()}}}, nil //nolint:nilerr // MCP convention: a tool failure is reported in the result (IsError), not as a protocol error
		}
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text}}}, nil
	})
	s.tools = append(s.tools, t.Name)
}
