package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	gctx "github.com/sutrakam/graphlume/internal/context"
	"github.com/sutrakam/graphlume/internal/registry"
)

type memoryArgs struct {
	ID     string // a note's number, alone
	Query  string
	Within string
	Type   string
	Limit  int
}

const (
	defaultMemoryItems = 10
	maxMemoryItems     = 50
	// memoryRowRunes is how much of a note a row shows.
	memoryRowRunes = 160
	// maxMemoryHints is how many notes a hint names.
	maxMemoryHints = 3
)

// memoryMatch turns what a caller typed into a full-text expression that
// matches notes with any of the words. Notes are short, so one that has every
// word of a question is rare; bm25 puts those with more of them first.
func memoryMatch(query string) string {
	query, _ = clipSearchQuery(query)
	var terms []string
	for _, w := range wordRuns(query) {
		if q := `"` + strings.ToLower(w) + `"`; !slices.Contains(terms, q) {
			terms = append(terms, q)
		}
	}
	return strings.Join(terms, " OR ")
}

// memorySearch answers with the agent notes that match, each with its state
// against the code as it is indexed.
func (s *Server) memorySearch(ctx context.Context, req *sdk.CallToolRequest, args memoryArgs) (*sdk.CallToolResult, *Response, error) {
	kind := strings.ToLower(strings.TrimSpace(args.Type))
	if kind != "" && !slices.Contains(registry.NoteKinds, kind) {
		return failWith("invalid_argument", "Pass kind as one of: "+strings.Join(registry.NoteKinds, ", ")+", or omit it.", "unknown note type %q", kind)
	}
	if args.Limit < 0 {
		return failWith("invalid_argument", "Pass limit as a positive number, or omit it.", "limit must not be negative")
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}
	resp := &Response{IndexRevision: runID, IndexStatus: status}
	if id := strings.TrimPrefix(strings.TrimSpace(args.ID), "#"); id != "" {
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			return failWith("invalid_argument", "Pass name as the number of a note a memory_search row gave, or pass words in query.", "name is not a note's number")
		}
		note, err := s.deps.Registry.AgentNoteByID(ctx, runID, n)
		if errors.Is(err, registry.ErrNotFound) || (err == nil && !inPathScope(s.deps.PathScope, notePath(note))) {
			return failWith("not_found", "Call memory_search with a query to list the notes there are.", "there is no note %d", n)
		}
		if err != nil {
			return failFrom(err, "read note %d: %v", n, err)
		}
		resp.Summary = fmt.Sprintf("Note %d, about %s.", n, noteSubject(note))
		resp.Items = []Item{memoryItem(note, 0)}
		return s.reply(ctx, req, resp)
	}

	match := memoryMatch(args.Query)
	if strings.TrimSpace(args.Query) != "" && match == "" {
		return s.guide(ctx, req, runID, status, "Nothing to search for: the query holds no letter or digit.",
			"Pass words from the note you are looking for, or omit query for the newest notes.")
	}
	limit := args.Limit
	if limit == 0 {
		limit = defaultMemoryItems
	}
	limit = min(limit, maxMemoryItems)
	notes, more, err := s.deps.Registry.SearchAgentNotes(ctx, runID, registry.NoteSearch{Match: match, Within: cleanPathHint(args.Within), Kind: kind, Limit: limit})
	if err != nil {
		return failFrom(err, "search the notes: %v", err)
	}
	notes = keepIn(s.deps.PathScope, notes, notePath)
	for _, n := range notes {
		resp.Items = append(resp.Items, memoryItem(n, memoryRowRunes))
	}
	resp.Summary = fmt.Sprintf("%d agent note(s) match, best first.", len(notes))
	if match == "" {
		resp.Summary = fmt.Sprintf("%d agent note(s), newest first.", len(notes))
	}
	if more {
		resp.markTruncated(fmt.Sprintf("showing %d notes and more match; add a word, or raise limit (maximum %d)", len(notes), maxMemoryItems))
	}
	if len(notes) == 0 {
		resp.Notes = append(resp.Notes, "No note matches. That says nothing about the code, only that no agent noted it.")
	}
	return s.reply(ctx, req, resp)
}

// memoryItem is a note as a row: its number as the name, so the row can be
// asked for whole, and its text cut to runes characters (0 for all of it).
func memoryItem(n registry.AgentNote, runes int) Item {
	subject := noteSubject(n)
	text := n.Text
	if runes > 0 {
		text = clipRunes(text, runes)
	}
	if len(n.Tags) > 0 {
		text += " [" + strings.Join(n.Tags, " ") + "]"
	}
	why := n.Kind + " about " + subject
	if n.Commit != "" {
		why += " at " + shortSHA(n.Commit)
	}
	return Item{
		Kind: gctx.AgentNoteKind, Name: strconv.FormatInt(n.ID, 10), Path: notePath(n), NoteState: n.State,
		Why: why + "; " + n.State, Excerpt: gctx.FrameAgentNote(markedNote(n.State, subject, text)),
	}
}

// attachMemoryHint tells an answer's reader that agents left notes about what
// it is about, and how to read them. An answer that shows notes already, or
// about code with none, gets nothing. Only the notes' numbers, kinds and
// states are told: this line is GraphLume's own metadata, and a note's words
// are an agent's.
func (s *Server) attachMemoryHint(ctx context.Context, r *Response, t answerTarget) {
	if s.deps.Registry == nil || r.IndexRevision == 0 || t.path == "" || r.noMemoryHint {
		return
	}
	for _, it := range r.Items {
		if it.Kind == gctx.AgentNoteKind {
			return
		}
	}
	inFile, err := s.deps.Registry.AgentNotesInFile(ctx, r.IndexRevision, t.path)
	if err != nil || len(inFile) == 0 {
		return
	}
	var about []registry.AgentNote
	for _, n := range inFile {
		// A definition's own notes and its file's; for a file, every note in it.
		if name := noteKeyName(n.SymbolKey); (t.name == "" || name == "" || name == t.name) && n.State != registry.NoteOrphaned {
			about = append(about, n)
		}
	}
	if len(about) == 0 {
		return
	}
	// The ones that hold first, then the newest.
	slices.SortStableFunc(about, func(a, b registry.AgentNote) int {
		if ac, bc := a.State == registry.NoteCurrent, b.State == registry.NoteCurrent; ac != bc {
			if ac {
				return -1
			}
			return 1
		}
		return int(b.ID - a.ID)
	})
	subject := t.name
	if subject == "" {
		subject = t.path
	}
	var parts []string
	for _, n := range about[:min(len(about), maxMemoryHints)] {
		state := ""
		if n.State != registry.NoteCurrent {
			state = ", " + n.State
		}
		parts = append(parts, fmt.Sprintf("#%d %s%s", n.ID, n.Kind, state))
	}
	if rest := len(about) - len(parts); rest > 0 {
		parts = append(parts, fmt.Sprintf("%d more", rest))
	}
	how := fmt.Sprintf("graphlume {action: \"memory_search\", name: \"%d\"}", about[0].ID)
	if !s.hasTool("graphlume") {
		how = fmt.Sprintf("'graphlume note show %d'", about[0].ID)
	}
	r.memoryHint = fmt.Sprintf("Agents left %s about %s (%s), not proved by the index. Read one with %s.",
		pluralCount(len(about), "note"), subject, strings.Join(parts, "; "), how)
	r.Notes = append(r.Notes, r.memoryHint)
}

// MemoryMatch is memoryMatch for the command line, so a search there finds
// what the memory_search action finds.
func MemoryMatch(query string) string { return memoryMatch(query) }

// NoteSubject names what a note is about for the command line: file::symbol,
// or the file.
func NoteSubject(n registry.AgentNote) string {
	if name := noteKeyName(n.SymbolKey); name != "" {
		return notePath(n) + "::" + name
	}
	return notePath(n)
}
