package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	gctx "github.com/sutrakam/graphlume/internal/context"
	"github.com/sutrakam/graphlume/internal/registry"
)

// noteArgs is the 'note' action: what the calling agent learned about a
// symbol, kept for the next agent with the symbol's content digest. An empty
// Kind stores a note, 'confirm' re-anchors the symbol's notes to its code as it is
// now, 'list' shows the notes in path with their state.
type noteArgs struct {
	Name, Path string
	Line       int
	Text       string
	Kind       string
	Type       string
	Tags       []string
}

// writeNotes runs fn with a registry the notes can be written through.
func (s *Server) writeNotes(ctx context.Context, fn func(*registry.Registry) error) error {
	if s.deps.WriteNotes != nil {
		return s.deps.WriteNotes(ctx, fn)
	}
	return fn(s.deps.Registry)
}

// backfilledKey is the stable key of a symbol of a file indexed before stable
// keys existed: its run's symbols are given theirs. "" when it has none.
func (s *Server) backfilledKey(ctx context.Context, sel selection) string {
	key := ""
	_ = s.writeNotes(ctx, func(reg *registry.Registry) error {
		if _, err := reg.BackfillStableKeys(ctx, sel.RunID); err != nil {
			return err
		}
		var err error
		key, err = reg.SymbolStableKey(ctx, sel.RunID, sel.Target.ID)
		return err
	})
	return key
}

// noteSymbol stores an agent note about one symbol in agent_notes, against the
// symbol's stable key and the digest of its content today. It writes no file
// and no edge.
func (s *Server) noteSymbol(ctx context.Context, req *sdk.CallToolRequest, args noteArgs) (*sdk.CallToolResult, *Response, error) {
	kind := strings.ToLower(strings.TrimSpace(args.Kind))
	switch kind {
	case "", "confirm", "list":
	default:
		return failWith("invalid_argument", "Pass kind: '' to store a note, 'confirm' to re-confirm a symbol's notes, or 'list' with path.", "unknown note kind: %s", args.Kind)
	}
	if kind == "list" {
		return s.listNotes(ctx, req, args)
	}
	aboutFile := kind == "" && strings.TrimSpace(args.Name) == "" && strings.TrimSpace(args.Path) != ""
	if strings.TrimSpace(args.Name) == "" && !aboutFile {
		return failWith("invalid_argument", "Pass name: the symbol the note is about, or path alone for a note about a file, then call note again.", "name must not be empty")
	}
	if kind == "" && strings.TrimSpace(args.Text) == "" {
		return failWith("invalid_argument", "Pass content: what you learned about the symbol, then call note again.", "content must not be empty")
	}
	if n := len([]rune(strings.TrimSpace(args.Text))); kind == "" && n > registry.MaxAgentNoteLen {
		return failWith("invalid_argument",
			fmt.Sprintf("Shorten content to at most %d characters, then call note again.", registry.MaxAgentNoteLen),
			"content is %d characters", n)
	}
	if !s.deps.Config.AllowEdits {
		return failWith("permission_denied", s.editDeniedHint(), "editing is disabled")
	}
	if aboutFile {
		return s.noteFile(ctx, req, args)
	}
	sel, sc, scResp := s.selectSymbol(ctx, req, symbolQuery{
		Tool: "note", Param: "name", PathParam: "path", LineParam: "line",
		Name: strings.TrimSpace(args.Name), Path: args.Path, Line: args.Line,
	})
	if sc != nil {
		return sc, scResp, nil
	}
	if kind == "confirm" {
		var n int
		err := s.writeNotes(ctx, func(reg *registry.Registry) error {
			var werr error
			n, werr = reg.ConfirmNotes(ctx, sel.RunID, sel.Target.ID)
			return werr
		})
		if err != nil {
			return failFrom(err, "confirm the notes about %s: %v", sel.Target.Name, err)
		}
		return s.reply(ctx, req, &Response{
			IndexRevision: sel.RunID,
			IndexStatus:   sel.Status,
			Summary:       fmt.Sprintf("Confirmed %d note(s) about %s (%s) against its code as it is now.", n, sel.Target.Name, sel.Target.Kind),
			Notes: []string{"Every agent note and annotate note about the symbol now reads current until the symbol changes again. " +
				"Confirm only after checking each note against the code: a confirmed note is shown without a stale marker."},
		})
	}
	key, err := s.deps.Registry.SymbolStableKey(ctx, sel.RunID, sel.Target.ID)
	if err != nil {
		return failFrom(err, "read the identity of %s: %v", sel.Target.Name, err)
	}
	if key == "" {
		key = s.backfilledKey(ctx, sel)
	}
	if key == "" {
		return failWith("invalid_argument",
			"This symbol has no stable identity in the index yet, so a note could not follow it. Re-index, then call note again.",
			"symbol %s has no stable key", sel.Target.Name)
	}
	n, res, resp := s.storeNote(ctx, req, sel.RunID, args, registry.NewNote{SymbolID: sel.Target.ID}, sel.Target.Name)
	if res != nil {
		return res, resp, nil
	}
	return s.reply(ctx, req, &Response{
		IndexRevision: sel.RunID,
		IndexStatus:   sel.Status,
		noMemoryHint:  true,
		Summary:       fmt.Sprintf("Stored note %d (%s) about %s (%s), shown as %q.", n.ID, n.Kind, sel.Target.Name, sel.Target.Kind, gctx.AgentNoteFrame),
		Notes: []string{fmt.Sprintf(
			"pack and context show the note after %s, other answers about it say that it exists, and memory_search finds it by its words. Once %s changes the note is shown marked STALE until you check it and call note with kind 'confirm'; once it is deleted, renamed or moved the note is ORPHANED, listed by note with kind 'list', and deleted after %d days. At most %d notes are kept per symbol, oldest dropped.",
			sel.Target.Name, sel.Target.Name, registry.NoteOrphanRetention/86400, registry.MaxAgentNotesPerSymbol)},
	})
}

// storeNote writes one note through writeNotes. res is set when it was not
// stored.
func (s *Server) storeNote(ctx context.Context, req *sdk.CallToolRequest, runID int64, args noteArgs, in registry.NewNote, about string) (registry.AgentNote, *sdk.CallToolResult, *Response) {
	in.Text, in.Kind, in.Tags, in.Session = args.Text, args.Type, args.Tags, s.callIdentity(req).session
	if p := s.provenanceFor(ctx, runID); p != nil {
		in.Commit = p.BuiltAtSHA
	}
	var n registry.AgentNote
	err := s.writeNotes(ctx, func(reg *registry.Registry) error {
		var werr error
		n, werr = reg.AddAgentNote(ctx, runID, in)
		return werr
	})
	switch {
	case errors.Is(err, registry.ErrNoteRefused):
		res, r, _ := failEcho("invalid_argument",
			fmt.Sprintf("Pass type as one of %s, tags as up to 8 single words, and content of at most %d characters, then call note again.",
				strings.Join(registry.NoteKinds, ", "), registry.MaxAgentNoteLen),
			"the note was refused"+errEvidenceTail, err.Error())
		return n, res, r
	case errors.Is(err, registry.ErrNotFound):
		res, r, _ := failWith("not_found", "Pass the path of an indexed file, relative to the repository root, then call note again.",
			"%s is not in the index", about)
		return n, res, r
	case err != nil:
		res, r, _ := failFrom(err, "store the note about %s: %v", about, err)
		return n, res, r
	}
	return n, nil, nil
}

// noteFile stores a note about a file as a whole.
func (s *Server) noteFile(ctx context.Context, req *sdk.CallToolRequest, args noteArgs) (*sdk.CallToolResult, *Response, error) {
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}
	path := cleanPathHint(args.Path)
	if !inPathScope(s.deps.PathScope, path) {
		return failWith("not_found", "Pass the path of an indexed file, relative to the repository root, then call note again.", "%s is not in the index", path)
	}
	n, res, resp := s.storeNote(ctx, req, runID, args, registry.NewNote{Path: path}, path)
	if res != nil {
		return res, resp, nil
	}
	return s.reply(ctx, req, &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		noMemoryHint:  true,
		Summary:       fmt.Sprintf("Stored note %d (%s) about the file %s, shown as %q.", n.ID, n.Kind, path, gctx.AgentNoteFrame),
		Notes: []string{"Answers about the file say that the note exists, and memory_search finds it by its words. Any change to the file marks it STALE; " +
			"a note about one symbol lasts longer, since only a change to that symbol does."},
	})
}

// listNotes answers note with kind 'list': every agent note about a symbol in
// path, each with its state, orphaned ones included.
func (s *Server) listNotes(ctx context.Context, req *sdk.CallToolRequest, args noteArgs) (*sdk.CallToolResult, *Response, error) {
	path := strings.TrimSpace(args.Path)
	if path == "" {
		return failWith("invalid_argument", "Pass path: the file whose notes to list, then call note again.", "path must not be empty")
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}
	notes, err := s.deps.Registry.AgentNotesInFile(ctx, runID, path)
	if err != nil {
		return failFrom(err, "read the notes in %s: %v", path, err)
	}
	resp := &Response{IndexRevision: runID, IndexStatus: status}
	counts := map[string]int{}
	for _, n := range notes {
		counts[n.State]++
		name := noteSubject(n)
		resp.Items = append(resp.Items, Item{
			Kind: gctx.AgentNoteKind, Name: name, Path: path, NoteState: n.State,
			Why:     noteWhy(name, n.State),
			Excerpt: gctx.FrameAgentNote(markedNote(n.State, name, n.Text)),
		})
	}
	resp.Summary = fmt.Sprintf("%d agent note(s) in %s: %d current, %d stale, %d orphaned, %d unverified.", len(notes), path,
		counts[registry.NoteCurrent], counts[registry.NoteStale], counts[registry.NoteOrphaned], counts[registry.NoteUnverified])
	return s.reply(ctx, req, resp)
}

// noteSubject is what a note is about: its symbol's name, or its file's path.
func noteSubject(n registry.AgentNote) string {
	if name := noteKeyName(n.SymbolKey); name != "" {
		return name
	}
	return notePath(n)
}

// notePath is the file a note's subject is in.
func notePath(n registry.AgentNote) string {
	path, _, _ := strings.Cut(n.SymbolKey, "\x1f")
	return path
}

// noteKeyName is the symbol name a stable key ends with: the last descriptor,
// its kind prefix and parameter count stripped.
func noteKeyName(key string) string {
	_, chain, _ := strings.Cut(key, "\x1f")
	if i := strings.LastIndex(chain, "\x1e"); i >= 0 {
		chain = chain[i+1:]
	}
	if _, after, ok := strings.Cut(chain, ":"); ok {
		chain = after
	}
	if i := strings.IndexByte(chain, '('); i >= 0 {
		chain = chain[:i]
	}
	return chain
}

// markedNote is a note's text as an answer shows it: led by its state marker
// when it is not current.
func markedNote(state, name, text string) string {
	if m := registry.NoteStateMarker(state, name); m != "" {
		return m + " " + text
	}
	return text
}

// noteWhy is an agent note item's reason line for its state.
func noteWhy(name, state string) string {
	switch state {
	case registry.NoteCurrent:
		return gctx.AgentNoteFrame + ": written by an agent about " + name + " while it was as it is now; not proved by the index"
	case registry.NoteStale:
		return gctx.AgentNoteFrame + ", STALE: written about an earlier version of " + name + "; it may no longer hold"
	case registry.NoteOrphaned:
		return gctx.AgentNoteFrame + ", ORPHANED: " + name + " is no longer in the index"
	}
	return gctx.AgentNoteFrame + ", UNVERIFIED: not checked against " + name + " as it is now"
}

// maxAgentNoteSymbols bounds how many symbols of one answer have their agent
// notes looked up.
const maxAgentNoteSymbols = 8

// agentNotes are the stored notes about a symbol, as stored (redacted), each
// with its state. Errors read as no notes: a note is never needed for an
// answer to be right.
func (s *Server) agentNotes(ctx context.Context, runID, symbolID int64) []registry.AgentNote {
	notes, err := s.deps.Registry.AgentNotesFor(ctx, runID, symbolID)
	if err != nil {
		return nil
	}
	return notes
}

// packNoteSection is the pack section of the notes about sym, or false when
// there are none. A note that is not current carries its state marker.
func (s *Server) packNoteSection(ctx context.Context, runID int64, sym registry.SymbolHit) (gctx.PackSection, bool) {
	notes := s.agentNotes(ctx, runID, sym.ID)
	if len(notes) == 0 {
		return gctx.PackSection{}, false
	}
	lines := make([]string, len(notes))
	for i, n := range notes {
		lines[i] = gctx.FrameAgentNote(markedNote(n.State, sym.Name, n.Text))
	}
	return gctx.PackSection{
		Part:  gctx.PackPartNotes,
		Label: fmt.Sprintf("%s about %s (%s:%d)", gctx.AgentNoteFrame, sym.Name, sym.FilePath, sym.StartLine),
		Body:  strings.Join(lines, "\n"),
	}, true
}

// withAgentNotes puts each symbol item's notes right after it, each with its
// state. Only the first maxAgentNoteSymbols symbol items are looked up.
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
			for _, n := range s.agentNotes(ctx, runID, h.ID) {
				ni := gctx.AgentNoteItem(it, markedNote(n.State, it.Name, n.Text))
				ni.NoteState = n.State
				ni.Why = noteWhy(it.Name, n.State)
				out = append(out, ni)
			}
			break
		}
	}
	return out
}
