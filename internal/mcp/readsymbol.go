package mcp

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	afs "github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/edit"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
)

type readSymbolArgs struct {
	Tool string // the name the caller called it by
	Name string
	Path string
	Line int
}

// exploreWholeLines and exploreWholeBytes bound the definition explore shows
// whole. Most functions are inside them; a longer one is shown by its opening
// lines, since explore is also asked for by callers who want the graph alone.
const (
	exploreWholeLines = 80
	exploreWholeBytes = 4000
)

// wholeSource is every line of a definition that is short enough for explore
// to show whole, with the hash the symbol editors check, so that reading a
// function, seeing who calls it and editing it need no call in between. ok is
// false when the definition is too long, or its file is not the one the index
// read, or holds secrets: explore then shows the index's own excerpt.
func (s *Server) wholeSource(ctx context.Context, runID int64, t registry.SymbolHit) (shown, hash string, masked, ok bool) {
	if s.at != nil || t.StartLine < 1 || t.EndLine < t.StartLine || t.EndLine-t.StartLine >= exploreWholeLines {
		return "", "", false, false
	}
	f, err := s.readRepoFile(t.FilePath)
	if err != nil || f.isSecretBearing() {
		return "", "", false, false
	}
	indexed, err := s.deps.Registry.FileByPath(ctx, runID, t.FilePath)
	if err != nil || indexed == nil || indexed.ContentHash != afs.HashBytes(f.Src) {
		return "", "", false, false
	}
	view, err := edit.NewText(f.Src)
	if err != nil {
		return "", "", false, false
	}
	body := symbolLines(view.View, t.StartLine, t.EndLine)
	if body == "" || len(body) > exploreWholeBytes {
		return "", "", false, false
	}
	shown = f.maskValues(body)
	red, _ := security.Redact(shown)
	return shown, symbolHash(view.View, t.StartLine, t.EndLine), red != body, true
}

// maskedSourceNote warns that shown source is not the file's exact text.
const maskedSourceNote = "Values were masked in the source below, so it is not the file's exact text: do not write the masked lines back."

// readSymbol answers with every line of one definition, read from the file on
// disk once its bytes are known to be the ones the index read, so the index's
// line range is right for it. definition shows an excerpt; an agent about to
// replace a body needs all of it.
func (s *Server) readSymbol(ctx context.Context, req *sdk.CallToolRequest, args readSymbolArgs) (*sdk.CallToolResult, *Response, error) {
	q := symbolQuery{
		Tool: args.Tool, Param: "name", PathParam: "path", LineParam: "line",
		Name: strings.TrimSpace(args.Name), Path: args.Path, Line: args.Line,
	}
	sel, sc, scResp := s.selectSymbol(ctx, req, q)
	if sc != nil {
		return sc, scResp, nil
	}
	t := sel.Target
	f, err := s.readRepoFile(t.FilePath)
	if err != nil {
		return failEcho("not_found", "The file the index names cannot be read; re-index and call again.",
			args.Tool+": the file is not readable"+errEvidenceTail, err.Error())
	}
	if f.isSecretBearing() {
		return failWith("invalid_argument", "Environment, key and credential files are never served.",
			args.Tool+": %s is a credentials file; its contents are never served", f.Rel)
	}
	indexed, err := s.deps.Registry.FileByPath(ctx, sel.RunID, t.FilePath)
	if err != nil {
		return failFrom(err, "read the index's record of %s: %v", t.FilePath, err)
	}
	if indexed == nil || indexed.ContentHash != afs.HashBytes(f.Src) {
		return failWith("stale_index",
			"The file changed since it was indexed, so the index's line range for this symbol cannot be trusted. Call again after the update (graphlume action='index', or 'graphlume index'), or read the file.",
			"%s changed since it was indexed", t.FilePath)
	}
	view, err := edit.NewText(f.Src)
	if err != nil {
		return failEcho("unsupported", "Read this file by hand; the text under SOURCE EVIDENCE says why.",
			args.Tool+": the file is not text that can be read by symbol"+errEvidenceTail, err.Error())
	}
	body := symbolLines(view.View, t.StartLine, t.EndLine)
	if body == "" {
		return failWith("range_error", "Re-index and call again.", "the index's line range for %s is outside %s", t.Name, t.FilePath)
	}
	shown := f.maskValues(body)
	hash := symbolHash(view.View, t.StartLine, t.EndLine)
	r := &Response{
		symbolHash:    hash,
		IndexRevision: sel.RunID,
		IndexStatus:   sel.Status,
		Summary: fmt.Sprintf("%s (%s) at %s:%d-%d, whole. symbol_hash: %s", t.Name, t.Kind, t.FilePath, t.StartLine, t.EndLine,
			hash),
		Items: []Item{{
			Kind: t.Kind, Name: t.Name, FQN: t.FQN, Path: t.FilePath, Line: t.StartLine, EndLine: t.EndLine,
			Confidence: t.Confidence, Source: t.Source, Why: whyWholeSymbol, Excerpt: shown, ContentHash: indexed.ContentHash,
		}},
		wholeExcerpt: true,
		// No symbol_hash: an edit made with it would pass for one by an agent
		// that read the lines it cannot see here.
		cutSummary: fmt.Sprintf("%s (%s) at %s:%d-%d, not whole: it is too long for one answer. Do not replace its body from this text; edit the lines you mean (edit_symbol) or read the rest first.",
			t.Name, t.Kind, t.FilePath, t.StartLine, t.EndLine),
	}
	if note := sel.note(q); note != "" {
		r.Notes = append(r.Notes, note)
	}
	// Bound removes what Redact finds; either way the lines shown are not the
	// file's, and a body rebuilt from them would write the mask to disk.
	if red, _ := security.Redact(shown); red != body {
		r.Notes = append(r.Notes, maskedSourceNote)
	}
	if r.shrinkToBudget(budgetFrom(ctx), t.Signature) {
		r.cutSummary, r.symbolHash = "", ""
		r.Summary = fmt.Sprintf("%s (%s) at %s:%d-%d, not whole.", t.Name, t.Kind, t.FilePath, t.StartLine, t.EndLine)
	}
	res, out, err := s.reply(ctx, req, r)
	s.spared(ctx, out, SparedAnswer{Path: t.FilePath, FileBytes: int64(len(f.Src)), FileLines: bytes.Count(f.Src, []byte("\n")) + 1})
	return res, out, err
}
