package mcp

import (
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// frontdoorWriteActions are the front-door actions that can change a file on
// disk. They are the only write paths the server has: every standalone tool
// reads. `serve --read-only` removes them.
var frontdoorWriteActions = []string{"replace_body", "insert_after", "safe_delete"}

// isFrontdoorWriteAction reports whether a (normalised) action name is one of
// the write actions, aliases included.
func isFrontdoorWriteAction(action string) bool {
	switch action {
	case "replace_body", "replace_symbol_body", "insert_after", "insert_after_symbol",
		"safe_delete", "safe_delete_symbol":
		return true
	}
	return false
}

// annotate sets the behaviour hints on a tool that has none. Every tool is annotated here, in the one
// place that registers them, so a new tool cannot be left unannotated.
func (s *Server) annotate(t *sdk.Tool) {
	if t.Annotations == nil {
		no := false
		a := &sdk.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: &no, OpenWorldHint: &no}
		if t.Name == "graphlume" && s.deps.Config.AllowEdits && !s.deps.Config.ReadOnly {
			// The front door carries the edit actions, and edits are on.
			yes := true
			a.ReadOnlyHint, a.DestructiveHint = false, &yes
		}
		t.Annotations = a
	}
}
