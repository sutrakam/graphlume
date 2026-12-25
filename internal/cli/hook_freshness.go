package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/gitexec"
	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/hookrouter"
	"github.com/sutrakam/graphlume/internal/repeats"
)

func newHookFreshnessCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "freshness",
		Short: "Say in one line when the index is behind HEAD or has diverged (SessionStart, and PostToolUse after a git commit, merge or rebase)",
		Long: `Reads a SessionStart or PostToolUse event as JSON on standard input.

At the start of a session, and after a Bash 'git commit', 'git merge' or
'git rebase', it prints one line when the index was built at a commit that is
behind HEAD or is not in HEAD's history, and nothing otherwise. It only reads
the index's recorded commit and asks Git about it: it never starts an index,
resolve or watch. After a compaction or /clear it also drops the record of what
the session's Reads returned, so the next Read of a file is sent in full, and
leaves a mark in ~/.graphlume/forgets, which 'hook caller' passes on, so that
GraphLume's server sends source and explanations again too. It always exits 0.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if out := freshnessAnswer(cmd.Context(), g, cmd.InOrStdin(), indexedRevision); len(out) > 0 {
				_, _ = cmd.OutOrStdout().Write(out)
			}
			return nil
		},
	}
}

// freshnessEvent is the part of a SessionStart or PostToolUse event used.
type freshnessEvent struct {
	Event     string         `json:"hook_event_name"`
	SessionID string         `json:"session_id"`
	AgentID   string         `json:"agent_id"`
	Source    string         `json:"source"`
	CWD       string         `json:"cwd"`
	ToolName  string         `json:"tool_name"`
	ToolInput map[string]any `json:"tool_input"`
}

// freshnessLimit bounds the whole answer; a test raises it on a loaded machine.
var freshnessLimit = hookWallLimit

var hexRevision = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// indexedRevision is the commit the project's committed index run was built
// at, "" when there is no index or it does not say.
func indexedRevision(ctx context.Context, root string) string {
	ix, stop := openHookIndex(ctx, root)
	if ix == nil {
		return ""
	}
	defer stop()
	return ix.Revision()
}

// freshnessAnswer is the hook's answer, nil for nothing to say. It fails open:
// an error, a panic or the deadline leave it silent. rev says the commit the
// index was built at.
func freshnessAnswer(ctx context.Context, g *Global, stdin io.Reader, rev func(context.Context, string) string) (answer []byte) {
	defer func() {
		if recover() != nil {
			answer = nil
		}
	}()
	if g.hookReadOnly {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, freshnessLimit)
	defer cancel()
	// The read is bounded by the deadline too: a standard input that stays
	// open with no data, or half an object, kept the hook waiting forever
	// (Claude Code runs it on every SessionStart). The buffered channel lets
	// the reader finish and exit after the hook has given up.
	type decoded struct {
		in  freshnessEvent
		err error
	}
	done := make(chan decoded, 1)
	go func() {
		var d decoded
		defer func() {
			if recover() != nil {
				d.err = io.ErrUnexpectedEOF
			}
			done <- d
		}()
		d.err = json.NewDecoder(io.LimitReader(stdin, hookrouter.MaxPostInput)).Decode(&d.in)
	}()
	var in freshnessEvent
	select {
	case d := <-done:
		if d.err != nil {
			return nil
		}
		in = d.in
	case <-ctx.Done():
		return nil
	}
	switch in.Event {
	case "SessionStart":
	case "PostToolUse":
		command, _ := in.ToolInput["command"].(string)
		if in.ToolName != "Bash" || !hookrouter.MovesHead(command) {
			return nil
		}
	default:
		return nil
	}
	conversation := hookledger.ConversationID(in.SessionID, in.AgentID)
	lost := in.Event == "SessionStart" && (in.Source == "compact" || in.Source == "clear") && conversation != ""
	if lost || in.Event == "SessionStart" && in.Source == "resume" {
		// Before the project is looked for: a server can answer for a project
		// other than the one the session is in. A session resumed inside a
		// running client keeps the connection of the one it replaces, so what
		// the server sent on it was sent to another conversation.
		hookledger.NoteForget(conversation, time.Now())
	}
	root := hookRoot(g, in.CWD)
	if root == "" {
		return nil
	}
	if lost {
		hookledger.ForgetShown(ctx, root, conversation)
		repeats.Forget(conversation)
	}
	line := freshnessLine(ctx, root, rev(ctx, root))
	if line == "" {
		return nil
	}
	out, err := (&hookrouter.PostOutput{Hook: hookrouter.PostSpecific{Event: in.Event, Context: line}}).Encode()
	if err != nil {
		return nil
	}
	return out
}

// freshnessLine is the one line for an index built at indexed, "" when it is
// current, unknown or Git cannot say. Only Git's own hex output and a
// validated revision are put in it.
func freshnessLine(ctx context.Context, root, indexed string) string {
	if !hexRevision.MatchString(indexed) {
		return ""
	}
	head, err := gitexec.Command(ctx, root, "rev-parse", "HEAD").Output()
	h := strings.TrimSpace(string(head))
	if err != nil || !hexRevision.MatchString(h) || h == indexed {
		return ""
	}
	short := func(s string) string { return s[:7] }
	if err := gitexec.Command(ctx, root, "merge-base", "--is-ancestor", indexed, h).Run(); err == nil {
		out, err := gitexec.Command(ctx, root, "rev-list", "--count", indexed+".."+h).Output()
		n := strings.TrimSpace(string(out))
		if err != nil || n == "" || strings.Trim(n, "0123456789") != "" {
			return ""
		}
		plural := "s"
		if n == "1" {
			plural = ""
		}
		return fmt.Sprintf("GraphLume: the index was built at %s, %s commit%s behind HEAD (%s), so answers may not reflect them. "+
			"This hook starts nothing; 'graphlume index' catches it up.", short(indexed), n, plural, short(h))
	}
	return fmt.Sprintf("GraphLume: the index was built at %s, which is not in HEAD's (%s) history: the branch has diverged from it, so answers may describe code that is no longer here. "+
		"This hook starts nothing; 'graphlume index' rebuilds it.", short(indexed), short(h))
}
