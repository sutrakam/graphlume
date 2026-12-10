package mcp

import (
	"context"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	gctx "github.com/satyendrakumarsingh/graphlume/internal/context"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// noteArgs is the 'note' action: what the calling agent learned about a
// symbol, kept for the next agent while the symbol stays as it is.
type noteArgs struct {
	Name, Path string
	Line       int
	Text       string
}

// noteSymbol stores an agent note about one symbol in agent_notes, against the
// symbol's stable key and the digest of its content today. It writes no file
// and no edge.
func (s *Server) noteSymbol(ctx context.Context, req *sdk.CallToolRequest, args noteArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Name) == "" {
		return failWith("invalid_argument", "Pass name: the symbol the note is about, then call note again.", "name must not be empty")
	}
	if strings.TrimSpace(args.Text) == "" {
		return failWith("invalid_argument", "Pass content: what you learned about the symbol, then call note again.", "content must not be empty")
	}
	if n := len([]rune(strings.TrimSpace(args.Text))); n > registry.MaxAgentNoteLen {
		return failWith("invalid_argument",
			fmt.Sprintf("Shorten content to at most %d characters, then call note again.", registry.MaxAgentNoteLen),
			"content is %d characters", n)
	}
	if !s.deps.Config.AllowEdits {
		return failWith("permission_denied", s.editDeniedHint(), "editing is disabled")
	}
	sel, sc, scResp := s.selectSymbol(ctx, req, symbolQuery{
		Tool: "note", Param: "name", PathParam: "path", LineParam: "line",
		Name: strings.TrimSpace(args.Name), Path: args.Path, Line: args.Line,
	})
	if sc != nil {
		return sc, scResp, nil
	}
	key, err := s.deps.Registry.SymbolStableKey(ctx, sel.RunID, sel.Target.ID)
	if err != nil {
		return failFrom(err, "read the identity of %s: %v", sel.Target.Name, err)
	}
	if key == "" {
		// A file indexed before stable keys existed: give its symbols theirs.
		if _, berr := s.deps.Registry.BackfillStableKeys(ctx, sel.RunID); berr == nil {
			key, _ = s.deps.Registry.SymbolStableKey(ctx, sel.RunID, sel.Target.ID)
		}
	}
	if key == "" {
		return failWith("invalid_argument",
			"This symbol has no stable identity in the index yet, so a note could not follow it. Re-index, then call note again.",
			"symbol %s has no stable key", sel.Target.Name)
	}
	if _, err := s.deps.Registry.AddAgentNote(ctx, sel.RunID, sel.Target.ID, args.Text, s.callIdentity(req).session); err != nil {
		return failFrom(err, "store the note about %s: %v", sel.Target.Name, err)
	}
	return s.reply(ctx, req, &Response{
		IndexRevision: sel.RunID,
		IndexStatus:   sel.Status,
		Summary:       fmt.Sprintf("Stored a note about %s (%s), shown as %q.", sel.Target.Name, sel.Target.Kind, gctx.AgentNoteFrame),
		Notes: []string{fmt.Sprintf(
			"pack and context show the note after %s while %s stays as it is now; once it changes, moves or is deleted the note is never shown and the next index pass deletes it. At most %d notes are kept per symbol, oldest dropped.",
			sel.Target.Name, sel.Target.Name, registry.MaxAgentNotesPerSymbol)},
	})
}

// maxAgentNoteSymbols bounds how many symbols of one answer have their agent
// notes looked up.
const maxAgentNoteSymbols = 8

// agentNoteTexts are the stored notes about a symbol that still match it, as
// stored (redacted). Errors read as no notes: a note is never needed for an
// answer to be right.
func (s *Server) agentNoteTexts(ctx context.Context, runID, symbolID int64) []string {
	notes, err := s.deps.Registry.AgentNotesFor(ctx, runID, symbolID)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(notes))
	for _, n := range notes {
		out = append(out, n.Text)
	}
	return out
}

// packNoteSection is the pack section of the notes about sym, or false when
// there are none.
func (s *Server) packNoteSection(ctx context.Context, runID int64, sym registry.SymbolHit) (gctx.PackSection, bool) {
	texts := s.agentNoteTexts(ctx, runID, sym.ID)
	if len(texts) == 0 {
		return gctx.PackSection{}, false
	}
	lines := make([]string, len(texts))
	for i, t := range texts {
		lines[i] = gctx.FrameAgentNote(t)
	}
	return gctx.PackSection{
		Part:  gctx.PackPartNotes,
		Label: fmt.Sprintf("%s about %s (%s:%d)", gctx.AgentNoteFrame, sym.Name, sym.FilePath, sym.StartLine),
		Body:  strings.Join(lines, "\n"),
	}, true
}

// withAgentNotes puts each symbol item's notes right after it. Only the first
// maxAgentNoteSymbols symbol items are looked up.
func (s *Server) withAgentNotes(ctx context.Context, runID int64, items []gctx.Item) []gctx.Item {
	out := make([]gctx.Item, 0, len(items))
	looked := 0
	for _, it := range items {
		out = append(out, it)
		if it.Kind == gctx.AgentNoteKind || it.Kind == "file" || it.Name == "" || looked == maxAgentNoteSymbols {
			continue
		}
		looked++
		hits, err := s.deps.Registry.FindSymbolsByNamePaged(ctx, runID, it.Name, "", it.Path, 8, 0)
		if err != nil {
			continue
		}
		for _, h := range hits {
			if h.FilePath != it.Path || (it.Line != 0 && h.StartLine != it.Line) {
				continue
			}
			for _, t := range s.agentNoteTexts(ctx, runID, h.ID) {
				out = append(out, gctx.AgentNoteItem(it, t))
			}
			break
		}
	}
	return out
}
