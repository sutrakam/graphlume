package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/sandbox"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/tee"
)

type sandboxArgs struct {
	ID      string
	Mode    string
	Pattern string
	Line    int
	Limit   int
}

// maxKeptListed is how many kept outputs a call without an id lists.
const maxKeptListed = 20

// keepsOutputs reports a server that keeps what an answer had to cut: one
// that is for the person at this machine, may write its own state, and has
// the action that reads it back.
func (s *Server) keepsOutputs() bool {
	return s.deps.KeepOutputs && !s.deps.Config.ReadOnly && len(s.deps.PathScope) == 0 &&
		s.deps.Config.RepoRoot != "" && s.hasTool("graphlume")
}

// wholeText is the text of an answer whose one item is the answer, before
// anything is cut from it.
func (r *Response) wholeText() string {
	if !r.wholeExcerpt || len(r.Items) != 1 || security.IsSecretBearingPath(r.Items[0].Path) {
		return ""
	}
	return r.Items[0].Excerpt
}

// wasCut reports an answer that would say its text is whole and no longer is.
func (r *Response) wasCut() bool {
	return r.cutSummary != "" && len(r.Items) == 1 && strings.HasSuffix(r.Items[0].Excerpt, truncatedMark)
}

// wholeRow is one whole definition a batch answers with: its hash, and the
// line that takes the place of the one that gave the hash if the row is cut.
type wholeRow struct {
	hash, cut string
}

// settleWholes takes back the hash of every whole definition of a batch that
// was cut or dropped to fit, and says so. It reports whether it changed one.
func (r *Response) settleWholes() bool {
	changed := false
	for i, w := range r.wholes {
		if w.hash == "" || slices.ContainsFunc(r.Items, func(it Item) bool {
			return it.wholeHash == w.hash && !strings.HasSuffix(it.Excerpt, truncatedMark)
		}) {
			continue
		}
		for n := range r.Notes {
			if strings.Contains(r.Notes[n], "symbol_hash: "+w.hash) {
				r.Notes[n], changed = w.cut, true
			}
		}
		r.wholes[i].hash = ""
	}
	return changed
}

// keepCutText keeps whole, an answer's text before Bound, when Bound cut it,
// and says in the answer how to read the rest. The id follows from the text,
// so the same question gives the same answer byte for byte. A text that could
// not be kept leaves the answer as it was: cut, and marked as cut.
func (s *Server) keepCutText(r *Response, whole string) {
	if whole == "" || len(r.Items) != 1 || !s.keepsOutputs() {
		return
	}
	red, _ := security.Redact(whole)
	shown, cut := strings.CutSuffix(r.Items[0].Excerpt, truncatedMark)
	if !cut || len(shown) >= len(red) {
		return
	}
	id, err := tee.Keep(s.deps.Config.RepoRoot, red, time.Now())
	if err != nil {
		return
	}
	r.Notes = append(r.Notes, fmt.Sprintf(
		"The text below is cut after its line %d of %d. All of it is kept: read on with graphlume {action: \"sandbox_query\", sandbox_id: %q, kind: \"lines\", line: %d}.",
		strings.Count(shown, "\n")+1, strings.Count(red, "\n")+1, id, strings.Count(shown, "\n")+1))
}

// sandboxQuery reads part of a kept output, or lists what is kept.
func (s *Server) sandboxQuery(ctx context.Context, req *sdk.CallToolRequest, args sandboxArgs) (*sdk.CallToolResult, *Response, error) {
	if !s.keepsOutputs() {
		return failWith("unsupported",
			"Kept outputs are served only to the person at this machine: over stdio, by a server started without --read-only.",
			"this server keeps no outputs")
	}
	mode := strings.ToLower(strings.TrimSpace(args.Mode))
	if mode != "" && !slices.Contains(sandbox.Modes, mode) {
		return failWith("invalid_argument", "Pass kind as one of: "+strings.Join(sandbox.Modes, ", ")+".", "unknown kind %q", mode)
	}
	id := strings.TrimSpace(args.ID)
	query := strings.TrimSpace(args.Pattern) != ""
	if mode == "" && query && id != "" {
		mode = sandbox.ModeGrep
	}
	root := s.deps.Config.RepoRoot
	// What is kept is not the index's, but the run is named so the provenance
	// line describes the index there is.
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		runID, status = 0, "absent"
	}
	prov := s.provenanceFor(ctx, runID)
	if prov != nil {
		prov.Caveat = "This text is an output kept when it was made, not the index or the files as they are now. " + prov.Caveat
	}
	resp := &Response{IndexRevision: runID, IndexStatus: status, Provenance: prov}

	if query && (id == "" || (mode != sandbox.ModeGrep && mode != sandbox.ModeJSON)) {
		resp.Notes = append(resp.Notes, "query was not used: it is searched for in one kept output, named by sandbox_id, with kind=grep, or is the path for kind=json.")
	}

	if id == "" {
		kept, err := tee.ListKept(root)
		if err != nil {
			return failFrom(err, "list the kept outputs: %v", err)
		}
		resp.Summary = fmt.Sprintf("%d output(s) are kept; pass one's name as sandbox_id.", len(kept))
		if len(kept) > maxKeptListed {
			resp.Summary = fmt.Sprintf("%d outputs are kept; the newest %d are listed. Pass one's name as sandbox_id.", len(kept), maxKeptListed)
			kept = kept[:maxKeptListed]
		}
		for _, k := range kept {
			resp.Items = append(resp.Items, Item{Kind: "output", Name: k.ID,
				Why: fmt.Sprintf("%d bytes, kept %s", k.Bytes, k.At.UTC().Format(time.RFC3339))})
		}
		return s.reply(ctx, req, resp)
	}

	text, err := tee.ReadKept(root, id)
	switch {
	case errors.Is(err, tee.ErrNotKept):
		return failWith("not_found",
			"Call sandbox_query without sandbox_id to list what is kept. Outputs are kept for 7 days, the newest 50 of each kind; if this one is gone, run the command or the call again.",
			"nothing is kept under that sandbox_id")
	case errors.Is(err, tee.ErrNotRedacted):
		return failWith("permission_denied", "Run the command again: its new log is redacted as it is written.",
			"the kept output still holds something that looks like a credential, so it is not served")
	case err != nil:
		return failFrom(err, "read the kept output: %v", err)
	}
	res, err := sandbox.Run(text, sandbox.Query{Mode: mode, Pattern: args.Pattern, Line: args.Line, Count: args.Limit})
	if errors.Is(err, sandbox.ErrQuery) {
		return failEcho("invalid_argument", "The text under SOURCE EVIDENCE says what is wrong with the query. kind=summary shows what the output holds.",
			"the query cannot be answered"+errEvidenceTail, err.Error())
	}
	if err != nil {
		return failFrom(err, "query the kept output: %v", err)
	}
	if mode == "" {
		mode = sandbox.ModeSummary
	}
	resp.Summary = fmt.Sprintf("%s of a kept output: %d lines, %d bytes.", mode, res.Lines, res.Bytes)
	if mode == sandbox.ModeGrep {
		resp.Summary = fmt.Sprintf("%d of %d lines match.", res.Matches, res.Lines)
		if args.Line > 1 {
			resp.Summary = fmt.Sprintf("%d of %d lines match from line %d on.", res.Matches, res.Lines, args.Line)
		}
	}
	if res.Next > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf("More follows: pass line=%d (kind=%s) to read on.", res.Next, map[bool]string{true: "grep", false: "lines"}[mode == sandbox.ModeGrep]))
	}
	if res.Cut {
		resp.Notes = append(resp.Notes, "Something here was shortened, and says so where it was.")
	}
	if res.Text != "" {
		resp.Items = []Item{{Kind: "output", Name: id, Why: mode, Excerpt: strings.TrimSuffix(res.Text, "\n")}}
	}
	resp.wholeExcerpt = true
	out, r, err := s.reply(ctx, req, resp)
	s.spared(ctx, r, SparedAnswer{Kept: true, OfAnswer: tee.IsAnswer(id)})
	return out, r, err
}
