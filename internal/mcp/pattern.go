package mcp

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/edit"
	"github.com/sutrakam/graphlume/internal/pattern"
	"github.com/sutrakam/graphlume/internal/registry"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// The pattern action: structural search with a code snippet, and rewrite as
// a plan. A search reads the indexed files of one language and never writes.
// A rewrite answers with the plan (each file's diff) and, when every file of
// it still parses and editing is on, a plan_token; calling pattern again with
// that token writes exactly the planned contents, after re-checking that no
// file changed since the plan.

type patternArgs struct {
	Snippet   string
	Lang      string
	Within    string
	Limit     int
	Rewrite   string
	PlanToken string
}

// rewriteGrant is one file of a pattern rewrite's grant.
type rewriteGrant struct {
	Path     string
	WantHash string // the hash of the bytes the plan was made from
	After    []byte
}

// maxPatternExcerptLines bounds the text shown per match.
const maxPatternExcerptLines = 12

func (s *Server) patternAction(ctx context.Context, req *sdk.CallToolRequest, args patternArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.PlanToken) != "" {
		return s.applyPattern(ctx, req, args.PlanToken)
	}
	if strings.TrimSpace(args.Snippet) == "" {
		return frontdoorNeeds("pattern", "query must not be empty",
			"Pass query: a code snippet with placeholders ($X one node, $$$X any run of nodes), and lang")
	}
	lang := strings.ToLower(strings.TrimSpace(args.Lang))
	if !pattern.Supported(lang) {
		return frontdoorNeeds("pattern", fmt.Sprintf("lang %q is not one pattern supports", lang),
			"Pass lang: one of "+strings.Join(pattern.Languages(), ", "))
	}
	p, err := pattern.Compile(lang, args.Snippet)
	if err != nil {
		return failEcho("invalid_argument",
			"Write the snippet as code that parses in "+lang+", with $NAME for one node and $$$NAME for a run of nodes; the reason is under SOURCE EVIDENCE.",
			"the snippet was refused"+errEvidenceTail, err.Error())
	}
	var rw *pattern.Rewriter
	if args.Rewrite != "" {
		if rw, err = p.Rewriter(args.Rewrite); err != nil {
			return failEcho("invalid_argument",
				"Use in content only placeholders the snippet names; the reason is under SOURCE EVIDENCE.",
				"the rewrite was refused"+errEvidenceTail, err.Error())
		}
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}
	files, err := s.deps.Registry.FolderFiles(ctx, runID)
	if err != nil {
		return failFrom(err, "pattern: list files: %v", err)
	}
	lim := pattern.DefaultLimits()
	if args.Limit > 0 {
		lim.MaxMatches = min(args.Limit, s.limits.MaxItems)
	} else {
		lim.MaxMatches = min(lim.MaxMatches, s.limits.MaxItems)
	}
	ctx = withPrefixFilter(ctx, args.Within)
	res := s.patternSearch(ctx, p, files, args.Within, lim)
	resp := &Response{IndexRevision: runID, IndexStatus: status}
	if res.Truncated {
		resp.Truncated = true
		resp.TruncatedReason = strings.Join(res.Reasons, "; ")
	}
	if rw == nil {
		s.patternMatches(resp, res, lang)
		return s.reply(ctx, req, resp)
	}
	s.patternPlan(resp, rw.Plan(res), res, lang)
	return s.reply(ctx, req, resp)
}

// patternSearch searches the indexed files of p's language under within,
// reading each through the editor's bounded, contained loader.
func (s *Server) patternSearch(ctx context.Context, p *pattern.Pattern, files []registry.FolderFile, within string, lim pattern.Limits) pattern.Result {
	cands := make([]pattern.Candidate, len(files))
	for i, f := range files {
		cands[i] = pattern.Candidate{Path: f.Path, Lang: f.Language}
	}
	return pattern.Run(ctx, p, cands, within, lim, editorLoader(s.deps.Config.RepoRoot, lim.MaxFileBytes))
}

// editorLoader reads a file the way the editor does: inside the root, no
// symlinked component, a regular file, within the size limit.
func editorLoader(root string, maxBytes int64) func(path string) ([]byte, error) {
	ed := edit.New(root, edit.WithMaxFileBytes(maxBytes))
	return func(path string) ([]byte, error) {
		f, prob, err := ed.Load(path)
		switch {
		case err != nil:
			return nil, err
		case prob != nil:
			return nil, errors.New(prob.Reason)
		case !f.Exists:
			return nil, errors.New("no longer exists")
		}
		return f.Data, nil
	}
}

func (s *Server) patternMatches(resp *Response, res pattern.Result, lang string) {
	for _, m := range res.Matches {
		resp.Items = append(resp.Items, Item{
			Kind:    "pattern_match",
			Path:    m.Path,
			Line:    m.Line,
			Source:  "parse_tree",
			Excerpt: clipLines(m.Text, maxPatternExcerptLines),
			Why:     fmt.Sprintf("matches the pattern at %s:%d-%d", m.Path, m.Line, m.EndLine),
		})
	}
	resp.Summary = fmt.Sprintf("%d match(es) of the %s pattern in %d file(s) searched.", len(res.Matches), lang, res.Files)
	if len(res.Matches) == 0 {
		resp.Summary = fmt.Sprintf("No match of the %s pattern in %d file(s) searched.", lang, res.Files)
	}
	if res.Truncated {
		resp.Summary += " The search stopped early, so there may be more matches; narrow it with within."
	}
}

func (s *Server) patternPlan(resp *Response, plan pattern.Plan, res pattern.Result, lang string) {
	refused := 0
	for _, f := range plan.Files {
		it := Item{
			Kind:    "rewrite",
			Path:    f.Path,
			Line:    f.Lines[0],
			Source:  "parse_tree",
			Excerpt: f.Diff(),
			Why:     fmt.Sprintf("%d site(s) rewritten at lines %s", f.Sites, joinInts(f.Lines)),
		}
		if f.Refused != "" {
			refused++
			it.Kind = "rewrite_refused"
			it.Why = "refused: the rewritten file would not parse, so it cannot be applied"
		}
		resp.Items = append(resp.Items, it)
	}
	resp.Summary = fmt.Sprintf("Rewrite plan (nothing written): %d file(s) of the %s pattern, %d refused by the parse check.", len(plan.Files), lang, refused)
	if plan.Overlapping > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf("%d match(es) inside another match were left out of the plan.", plan.Overlapping))
	}
	switch {
	case len(plan.Files) == 0:
		resp.Summary = "Rewrite plan: no match, so nothing to rewrite."
	case refused > 0:
		resp.Notes = append(resp.Notes, "No plan_token: a planned file would not parse. Change the rewrite so every file still parses.")
	case res.Truncated:
		resp.Notes = append(resp.Notes, "No plan_token: the search stopped early, so the plan may miss matches. Narrow it with within and plan again.")
	default:
		tok, note := s.grantPattern(lang, plan)
		if tok == "" {
			resp.Notes = append(resp.Notes, note)
			break
		}
		resp.Notes = append(resp.Notes, "To write exactly this plan, call graphlume again with action='pattern' and plan_token="+tok+
			" (single use, valid 15 minutes). Every file is re-checked first; a file that changed since the plan stops the whole apply.")
	}
}

// grantPattern returns the token that applies plan, or why there is none.
func (s *Server) grantPattern(lang string, plan pattern.Plan) (token, note string) {
	if !s.deps.Config.AllowEdits || s.deps.Config.ReadOnly {
		return "", "Read-only: this plan cannot be applied. Editing is off for this server or token."
	}
	if s.grants() == nil {
		return "", "No plan_token: " + s.renameGrantsErr.Error()
	}
	ed := edit.New(s.deps.Config.RepoRoot)
	rewrites := make([]rewriteGrant, 0, len(plan.Files))
	for _, f := range plan.Files {
		cur, prob, err := ed.Load(f.Path)
		if err != nil || prob != nil || !cur.Exists || string(cur.Data) != string(f.Before) {
			return "", "No plan_token: " + f.Path + " changed or cannot be edited safely; plan again."
		}
		if _, prob := ed.Rewrite(cur, f.After); prob != nil {
			return "", "No plan_token: " + f.Path + " cannot be written: " + prob.Reason
		}
		rewrites = append(rewrites, rewriteGrant{Path: f.Path, WantHash: cur.Hash(), After: f.After})
	}
	tok, err := s.grants().mint(renameGrant{name: "pattern:" + lang, rewrites: rewrites}, s.clock())
	if err != nil {
		return "", "No plan_token: " + err.Error()
	}
	return tok, ""
}

// errPatternDelta: the files, once written, do not hold the planned content.
var errPatternDelta = errors.New("the written files differ from the plan")

// applyPatternToken writes the contents a pattern plan's token names. Each
// file is loaded, compared with the hash the plan saw, passed through the
// parse gate again, and written in one commit that restores every file if
// the check of the written files fails.
func (s *Server) applyPatternToken(ctx context.Context, token string) ([]string, error) {
	if !s.deps.Config.AllowEdits || s.deps.Config.ReadOnly {
		return nil, errRenameReadOnly
	}
	if s.grants() == nil {
		return nil, s.renameGrantsErr
	}
	gr, err := s.grants().redeem(token, s.clock())
	if err != nil {
		return nil, err
	}
	if gr.rewrites == nil {
		return nil, errRenameTokenUnknown
	}
	lang := strings.TrimPrefix(gr.name, "pattern:")
	gate := pattern.ParseGate(lang)
	ed := edit.New(s.deps.Config.RepoRoot)
	prepared := make([]edit.Prepared, 0, len(gr.rewrites))
	for _, rw := range gr.rewrites {
		f, prob, err := ed.Load(rw.Path)
		if err != nil {
			return nil, err
		}
		if prob != nil {
			return nil, fmt.Errorf("%s: %s", prob.Path, prob.Reason)
		}
		if !f.Exists || f.Hash() != rw.WantHash {
			return nil, fmt.Errorf("%w: %s changed after the plan", edit.ErrStale, rw.Path)
		}
		p, prob := ed.RewriteGated(f, rw.After, gate)
		if prob != nil {
			return nil, fmt.Errorf("%s: %s", prob.Path, prob.Reason)
		}
		prepared = append(prepared, p)
	}
	check := func(context.Context) error {
		for _, rw := range gr.rewrites {
			f, prob, err := ed.Load(rw.Path)
			if err != nil {
				return err
			}
			if prob != nil || string(f.Data) != string(rw.After) {
				return fmt.Errorf("%w: %s", errPatternDelta, rw.Path)
			}
		}
		return nil
	}
	if err := ed.CommitChecked(ctx, prepared, check); err != nil {
		return nil, err
	}
	files := make([]string, 0, len(prepared))
	for _, p := range prepared {
		files = append(files, p.Path)
	}
	sort.Strings(files)
	return files, nil
}

func (s *Server) applyPattern(ctx context.Context, req *sdk.CallToolRequest, token string) (*sdk.CallToolResult, *Response, error) {
	if !s.deps.Config.AllowEdits || s.deps.Config.ReadOnly {
		return failWith("permission_denied", s.editDeniedHint(), "editing is disabled")
	}
	files, err := s.applyPatternToken(ctx, token)
	switch {
	case errors.Is(err, errRenameTokenUnknown), errors.Is(err, errRenameTokenExpired):
		return failEcho("invalid_argument",
			"Plan the rewrite again to get a fresh plan_token; each token works once and for 15 minutes.",
			"the plan_token was refused"+errEvidenceTail, err.Error())
	case errors.Is(err, edit.ErrStale):
		return failEcho("stale_index",
			"A file changed after the plan, so nothing was written. Plan the rewrite again.",
			"a planned file changed"+errEvidenceTail, err.Error())
	case err != nil:
		return failEcho("edit_error",
			"Nothing was written; the reason is under SOURCE EVIDENCE. Plan the rewrite again.",
			"the rewrite could not be applied"+errEvidenceTail, err.Error())
	}
	resp := &Response{Summary: fmt.Sprintf("Applied the planned rewrite to %d file(s): %s. Each still parses; build and test, then re-index.",
		len(files), strings.Join(files, ", "))}
	return s.reply(ctx, req, resp)
}

// clipLines keeps the first n lines of text.
func clipLines(text string, n int) string {
	lines := strings.SplitN(text, "\n", n+1)
	if len(lines) <= n {
		return text
	}
	return strings.Join(lines[:n], "\n") + "\n…"
}

func joinInts(xs []int) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = fmt.Sprint(x)
	}
	return strings.Join(parts, ", ")
}
