package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/registry"
)

// annotateArgs is the 'annotate' action: a note the calling agent wrote about
// a symbol with its own tokens. GraphLume calls no model.
type annotateArgs struct {
	Name, Path string
	Line       int
	Text       string
	Kind       string
	Model      string
}

// annotateSymbol stores a model-written note for one symbol in llm_notes. It
// writes no file and no edge; the answer says the note is labelled llm.
func (s *Server) annotateSymbol(ctx context.Context, req *sdk.CallToolRequest, args annotateArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Name) == "" {
		return failWith("invalid_argument", "Pass name: the symbol the note is about, then call annotate again.", "name must not be empty")
	}
	if strings.TrimSpace(args.Text) == "" {
		return failWith("invalid_argument", "Pass content: the summary or remark you wrote, then call annotate again.", "content must not be empty")
	}
	if !s.deps.Config.AllowEdits {
		return failWith("permission_denied", s.editDeniedHint(), "editing is disabled")
	}
	sel, sc, scResp := s.selectSymbol(ctx, req, symbolQuery{
		Tool: "annotate", Param: "name", PathParam: "path", LineParam: "line",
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
		key = s.backfilledKey(ctx, sel)
	}
	if key == "" {
		return failWith("invalid_argument",
			"This symbol has no stable identity in the index yet, so a note could not follow it. Re-index, then call annotate again.",
			"symbol %s has no stable key", sel.Target.Name)
	}
	// The digest of the symbol as it is now, so a later answer can tell the
	// note went stale. A failed read stores none: the note reads unverified.
	_, digest, _ := s.deps.Registry.NoteIdentity(ctx, sel.RunID, sel.Target.ID)
	var n registry.LLMNote
	refused := false
	err = s.writeNotes(ctx, func(reg *registry.Registry) error {
		var werr error
		n, werr = reg.AddLLMNote(ctx, registry.LLMNote{SymbolKey: key, Kind: args.Kind, Text: args.Text, Model: args.Model, Digest: digest})
		refused = errors.Is(werr, registry.ErrNoteRefused)
		return werr
	})
	if err != nil && !refused {
		return failFrom(err, "store the note about %s: %v", sel.Target.Name, err)
	}
	if err != nil {
		return failWith("invalid_argument", "Fix the note (kind is summary or remark; content is 1 to 1200 characters; model is at most 80), then call annotate again.", "the note was refused")
	}
	return s.reply(ctx, req, &Response{
		IndexRevision: sel.RunID,
		IndexStatus:   sel.Status,
		Summary: fmt.Sprintf("Stored a %s for %s (%s), provenance %s.",
			n.Kind, sel.Target.Name, sel.Target.Kind, registry.LLMProvenance),
		Notes: []string{"The note is model-written. The symbol answer shows it labelled llm; it is not an edge and the index did not prove it. It follows the symbol across re-indexes of this index, but not across a rebuild of a damaged index that was set aside. Once the symbol changes the note is shown marked STALE until it is checked and confirmed with the note action, kind 'confirm'."},
	})
}

// maxLLMNoteSymbols bounds how many shown definitions have their model-written
// notes looked up in one answer.
const maxLLMNoteSymbols = 5

// llmNotes are the notes annotate stored for the first shown definitions,
// each labelled with its provenance: a model wrote it, the index did not
// prove it. A note that is not current (stale, or unverified when written
// before notes kept a digest) leads with its state marker. A note follows a symbol's stable key, so it survives a re-index
// of the same index file; a damaged index that is set aside takes its notes
// with it.
func (s *Server) llmNotes(ctx context.Context, runID int64, syms []registry.SymbolHit) []string {
	var out []string
	for i, sym := range syms {
		if i == maxLLMNoteSymbols {
			break
		}
		key, err := s.deps.Registry.SymbolStableKey(ctx, runID, sym.ID)
		if err != nil || key == "" {
			continue
		}
		notes, err := s.deps.Registry.LLMNotesFor(ctx, runID, key)
		if err != nil {
			continue
		}
		for _, n := range notes {
			by := ""
			if n.Model != "" {
				by = ", written by " + n.Model
			}
			out = append(out, fmt.Sprintf("[%s %s of %s%s; not proved by the index] %s",
				registry.LLMProvenance, n.Kind, sym.Name, by, markedNote(n.State, sym.Name, n.Text)))
		}
	}
	return out
}
