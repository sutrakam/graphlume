package mcp

import (
	"slices"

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

// alwaysLoadTools are the core tools a client should load at session start
// instead of deferring behind tool search.
var alwaysLoadTools = []string{"context", "symbol", "search"}

// Tool profiles for subagents: a short allow-list of tools, chosen by
// `serve --tool-profile`. scout is the eight a read-only explorer needs;
// analysis adds the five that answer "what does this change touch".
var (
	scoutTools    = []string{"context", "overview", "search", "symbol", "definition", "references", "callers", "explore"}
	analysisTools = append(slices.Clone(scoutTools), "tests", "impact", "outline", "plan", "callees")
)

// ToolProfileNames returns the tools a named tool profile exposes, and false
// for a name that is not one.
func ToolProfileNames(name string) ([]string, bool) {
	switch name {
	case "scout":
		return slices.Clone(scoutTools), true
	case "analysis":
		return slices.Clone(analysisTools), true
	}
	return nil, false
}

// ToolProfileFlagUsage documents --tool-profile.
const ToolProfileFlagUsage = "expose only a subagent's tool set: scout (8 tools) or analysis (13); empty keeps the --profile tools"

// annotate sets the behaviour hints on a tool that has none, and the
// always-load hint on the core tools. Every tool is annotated here, in the one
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
	if slices.Contains(alwaysLoadTools, t.Name) {
		if t.Meta == nil {
			t.Meta = sdk.Meta{}
		}
		t.Meta["anthropic/alwaysLoad"] = true
	}
}
