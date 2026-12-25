package cli

import (
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/hookrouter"
)

func newHookCallerCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "caller",
		Short: "Tell GraphLume's server which agent makes a GraphLume call, and whether it was compacted (PreToolUse)",
		Long: `Reads a PreToolUse event for an mcp__graphlume__* tool as JSON on standard input.

GraphLume's server sends a conversation each explanation, and unchanged source,
once. A helper agent shares its parent's connection but starts with an empty
context, and a conversation that was compacted or cleared has lost what it was
sent; the call the server receives says neither. For a helper's call, and for a
call of a session 'hook freshness' saw compacted, cleared or resumed, this keeps
a note in ~/.graphlume/callers for a few minutes: a hash of the call's id, with
a hash of the agent's or the time of the compaction. For any other call it
keeps nothing.

It prints nothing, decides nothing about the call and always exits 0.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			noteCaller(g, cmd.InOrStdin(), time.Now())
			return nil
		},
	}
}

// noteCaller is the caller hook for the event on stdin.
func noteCaller(g *Global, stdin io.Reader, now time.Time) {
	defer func() { _ = recover() }() // a hook must never fail the user's call
	in, ok := readPreTool(stdin, hookInputWait)
	if !ok || g.hookReadOnly || !hookrouter.GraphLumeTool(in.ToolName) {
		return
	}
	hookledger.NoteCaller(in.ToolUseID, in.SessionID, in.AgentID, now)
}
