// Package hookrouter decides what Claude Code's PreToolUse hook does with a
// Bash, Read or Grep call: let it through, run it under `graphlume hook wrap`,
// or answer it from the index.
//
// It never allows anything. A rewritten command carries no permission
// decision, so Claude Code asks whatever it would have asked; and because
// Claude Code matches the user's rules against the REWRITTEN command, a
// rewrite that would change what those rules say is not made (permissions.go).
// Every doubt, error and timeout is a passthrough.
package hookrouter

import (
	"bytes"
	"context"
	"encoding/json"
	"io"

	"github.com/sutrakam/graphlume/internal/hookledger"
)

// Event is the one hook event this package answers.
const Event = "PreToolUse"

// MaxInput bounds the hook's input. A Write's contents can be large, but no
// tool this package looks at has an input near it.
const MaxInput = 4 << 20

// Input is what Claude Code sends a PreToolUse hook.
type Input struct {
	SessionID      string         `json:"session_id"`
	AgentID        string         `json:"agent_id"` // set for a call of a helper agent
	ToolUseID      string         `json:"tool_use_id"`
	CWD            string         `json:"cwd"`
	PermissionMode string         `json:"permission_mode"`
	ToolName       string         `json:"tool_name"`
	ToolInput      map[string]any `json:"tool_input"`
	// Partial marks a ToolInput that may lack keys the call has (the resident
	// hook of an earlier install passes a fixed few). Claude Code replaces the
	// whole input with the one a hook returns, so no Bash command is rewritten
	// from a partial one: its timeout and run_in_background would be dropped.
	Partial bool `json:"-"`
	// AgentUnknown marks an input that does not say which agent of the session
	// is calling (the resident hook of an earlier install), so nothing may be
	// said of what that agent has already read.
	AgentUnknown bool `json:"-"`
}

// Output is what the hook answers; nothing is written for a passthrough.
type Output struct {
	Hook Specific `json:"hookSpecificOutput"`
}

// Specific is the PreToolUse part of an Output.
type Specific struct {
	Event    string         `json:"hookEventName"`
	Decision string         `json:"permissionDecision,omitempty"`
	Reason   string         `json:"permissionDecisionReason,omitempty"`
	Input    map[string]any `json:"updatedInput,omitempty"`
	Context  string         `json:"additionalContext,omitempty"`
}

// ReadInput reads one Input. SessionID comes back as the session's and the
// agent's together (hookledger.ConversationID): a helper agent has a context
// of its own, and what the main conversation read is not in it. Numbers keep the form they were written in, so
// an input handed back is the input that came.
func ReadInput(r io.Reader) (Input, error) {
	var in Input
	dec := json.NewDecoder(io.LimitReader(r, MaxInput))
	dec.UseNumber()
	err := dec.Decode(&in)
	in.SessionID = hookledger.ConversationID(in.SessionID, in.AgentID)
	return in, err
}

// Encode is o as one line of JSON.
func (o Output) Encode() ([]byte, error) { return encodeLine(o) }

func encodeLine(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // && and > are ordinary in a command
	err := enc.Encode(v)
	return b.Bytes(), err
}

// cloneToolInput copies a tool input, deeply, so changing one key leaves the
// input that came as it was. Claude Code replaces the whole input with the one
// returned, so every key must be in it.
func cloneToolInput(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch v := v.(type) {
	case map[string]any:
		return cloneToolInput(v)
	case []any:
		c := make([]any, len(v))
		for i := range v {
			c[i] = cloneValue(v[i])
		}
		return c
	}
	return v
}

func rewrite(in map[string]any, command string) *Output {
	updated := cloneToolInput(in)
	updated["command"] = command
	return &Output{Specific{Event: Event, Input: updated}}
}

func deny(reason string) *Output {
	return &Output{Specific{Event: Event, Decision: "deny", Reason: reason}}
}

// SessionLedger is what the hook knows of the session from its own ledger
// (.graphlume/hooks.db). Each method answers false when it does not know.
type SessionLedger interface {
	// DeniedRead: the Read guard already answered a whole-file Read of this
	// path (hookledger.FileKey of file_path) in this session.
	DeniedRead(ctx context.Context, session, hash string) bool
	// Focus: the line the session's latest GraphLume answer named in the
	// file whose repository-relative path has this PathKey.
	Focus(ctx context.Context, session, pathKey string) (line int, ok bool)
	// NarrowedUnread: the hook narrowed a Read of this path and the session
	// has not read it whole since.
	NarrowedUnread(ctx context.Context, session, hash string) bool
	// WriteDenied: the interlock denied a Write of this path since the hook
	// last narrowed a Read of it.
	WriteDenied(ctx context.Context, session, hash string) bool
	// Shown: what the session's last Read of this path with this offset and
	// limit (0: not given) returned, as the SHA-256 of its lines and a size.
	Shown(ctx context.Context, session, hash string, offset, limit int) (contentHash string, bytes int64, ok bool)
}

// narrow is a Read rewritten to lines start..end. Like rewrite it decides no
// permission, so Claude Code asks what it would have asked. In auto mode it
// may deny the changed call; the agent's next whole-file Read then passes
// (SessionLedger.DeniedRead).
func narrow(in map[string]any, start, end int, note string) *Output {
	updated := cloneToolInput(in)
	updated["offset"] = start
	updated["limit"] = end - start + 1
	return &Output{Specific{Event: Event, Input: updated, Context: note}}
}
