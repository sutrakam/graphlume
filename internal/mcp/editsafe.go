package mcp

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/satyendrakumarsingh/graphlume/internal/edit"
	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// maxBatchEdits bounds one batch_edit call.
const maxBatchEdits = 50

// batchEditItem is one symbol replacement of a batch_edit call.
type batchEditItem struct {
	Name    string `json:"name" jsonschema:"The symbol whose body is replaced."`
	Path    string `json:"path,omitempty" jsonschema:"File path to disambiguate the symbol."`
	Line    int    `json:"line,omitempty" jsonschema:"1-based line the definition starts on."`
	Content string `json:"content" jsonschema:"The symbol's new body."`
}

// plannedEdit is a batch item resolved to a symbol span in a file.
type plannedEdit struct {
	item       batchEditItem
	name, kind string
	path       string
	start, end int
	runID      int64
	status     string
}

// syntaxErrorCount parses src as path's language and returns how many syntax
// errors the parser reported, and the 1-based line of the first. ok is false
// when no grammar applies, so there is nothing to check.
func syntaxErrorCount(ctx context.Context, path string, src []byte) (count, firstLine int, ok bool) {
	p := parse.NewRegistry().ForFile(path)
	if p == nil {
		return 0, 0, false
	}
	res, err := p.Parse(ctx, path, src)
	if err != nil || res == nil {
		return 0, 0, false
	}
	if res.Reason == "syntax_errors" || res.ErrorNodes+res.MissingTokens > 0 {
		return res.ErrorNodes + res.MissingTokens, res.FirstErrorLine, true
	}
	return 0, 0, true
}

// editSymbol replaces one symbol's body and refuses a result that does not
// parse. It is a batch of one.
func (s *Server) editSymbol(ctx context.Context, req *sdk.CallToolRequest, item batchEditItem, dryRun bool) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(item.Name) == "" {
		return failWith("invalid_argument", "Pass a non-empty name, then call edit_symbol again.", "name must not be empty")
	}
	return s.applyEdits(ctx, req, []batchEditItem{item}, dryRun, "edit_symbol")
}

// batchEdit replaces several symbols' bodies, in one or more files, as one
// unit: if any symbol is missing or any result fails to parse, nothing is
// written.
func (s *Server) batchEdit(ctx context.Context, req *sdk.CallToolRequest, items []batchEditItem, dryRun bool) (*sdk.CallToolResult, *Response, error) {
	if len(items) == 0 {
		return failWith("invalid_argument", "Pass edits: a list of {name, content}, then call batch_edit again.", "edits must not be empty")
	}
	if len(items) > maxBatchEdits {
		return failWith("invalid_argument", fmt.Sprintf("Split the batch into calls of at most %d edits.", maxBatchEdits),
			"%d edits is over the limit of %d", len(items), maxBatchEdits)
	}
	return s.applyEdits(ctx, req, items, dryRun, "batch_edit")
}

func (s *Server) applyEdits(ctx context.Context, req *sdk.CallToolRequest, items []batchEditItem, dryRun bool, tool string) (*sdk.CallToolResult, *Response, error) {
	if !dryRun && !s.deps.Config.AllowEdits {
		return failWith("permission_denied", s.editDeniedHint(), "editing is disabled")
	}
	for i, it := range items {
		if strings.TrimSpace(it.Name) == "" {
			return failWith("invalid_argument", fmt.Sprintf("Pass a name for edits[%d], then call %s again.", i, tool), "edits[%d].name must not be empty", i)
		}
		if strings.TrimSpace(it.Content) == "" {
			return failWith("invalid_argument", fmt.Sprintf("Pass content for edits[%d], then call %s again.", i, tool), "edits[%d].content must not be empty", i)
		}
	}

	// 1. Resolve every symbol before reading or writing anything.
	var plans []plannedEdit
	var runID int64
	var status string
	for _, it := range items {
		q := symbolQuery{
			Tool: tool, Param: "name", PathParam: "path", LineParam: "line",
			Name: strings.TrimSpace(it.Name), Path: it.Path, Line: it.Line, Write: true,
		}
		sel, sc, scResp := s.selectSymbol(ctx, req, q)
		if sc != nil {
			// A missing or ambiguous symbol refuses the whole call: mark the
			// answer an error so a caller does not read it as applied.
			sc.IsError = true
			return sc, scResp, nil
		}
		t := sel.Target
		plans = append(plans, plannedEdit{item: it, name: t.Name, kind: t.Kind, path: t.FilePath,
			start: t.StartLine, end: t.EndLine, runID: sel.RunID, status: sel.Status})
		runID, status = sel.RunID, sel.Status
	}

	// 2. Group by file; apply bottom-up so earlier line numbers stay valid.
	byFile := map[string][]plannedEdit{}
	var files []string
	for _, p := range plans {
		if _, seen := byFile[p.path]; !seen {
			files = append(files, p.path)
		}
		byFile[p.path] = append(byFile[p.path], p)
	}
	sort.Strings(files)

	repoRoot := s.deps.Config.RepoRoot
	if repoRoot == "" {
		repoRoot, _ = os.Getwd()
	}
	type fileResult struct {
		path          string
		before, after string
	}
	var results []fileResult
	for _, path := range files {
		group := byFile[path]
		sort.SliceStable(group, func(i, j int) bool { return group[i].start > group[j].start })
		for i := 1; i < len(group); i++ {
			if group[i].end >= group[i-1].start {
				return failWith("invalid_argument", "Edit each symbol once, and do not edit a symbol together with one nested in it.",
					"%s and %s overlap in %s", group[i].name, group[i-1].name, path)
			}
		}
		raw, _, err := security.ReadFileContained(repoRoot, path, security.WithMaxBytes(s.maxServedFileBytes()))
		if err != nil {
			return failFrom(err, "read %s: %v", path, err)
		}
		before := string(raw)
		nLines := len(strings.Split(before, "\n"))
		text := before
		for _, p := range group {
			if p.start < 1 || p.end > nLines || p.start > p.end {
				return failWith("range_error", "Symbol line boundaries are out of range for current file contents. Re-index and retry.", "line out of range in %s", path)
			}
			text = spliceSymbolBody(text, path, p.start, p.end, p.item.Content, true)
		}

		// 3. The result must parse, unless the file was already broken and the
		// edit adds no error.
		if after, line, ok := syntaxErrorCount(ctx, path, []byte(text)); ok && after > 0 {
			was, _, _ := syntaxErrorCount(ctx, path, raw)
			if after > was {
				return failWith("syntax_error",
					"The edit would leave the file unparseable, so nothing was written. Fix the new body (balanced brackets, complete statements) and call again.",
					"%s would not parse after the edit (first error near line %d)", path, line)
			}
		}
		results = append(results, fileResult{path: path, before: before, after: text})
	}

	resp := &Response{IndexRevision: runID, IndexStatus: status}
	if len(plans) == 1 {
		p := plans[0]
		resp.Summary = fmt.Sprintf("Replaced implementation body of %s (%s) at %s:%d-%d.", p.name, p.kind, p.path, p.start, p.end)
	} else {
		resp.Summary = fmt.Sprintf("Replaced %d symbol bodies in %d file(s).", len(plans), len(files))
	}
	why := "replaced_body"
	if dryRun {
		why = "diff_preview"
		resp.Notes = append(resp.Notes, "[dry-run] No changes written to disk.")
	}
	for _, r := range results {
		first := byFile[r.path][len(byFile[r.path])-1]
		resp.Items = append(resp.Items, Item{
			Kind: first.kind, Name: first.name, Path: r.path, Line: first.start,
			Why: why, Excerpt: generateUnifiedDiff(r.path, r.before, r.after),
		})
	}
	if dryRun {
		return s.reply(ctx, req, resp)
	}

	// 4. Prepare every file, then commit them together; the editor restores
	// all of them if a write fails.
	ed := edit.New(repoRoot)
	var prepared []edit.Prepared
	for _, r := range results {
		wantHash := ""
		if f, _ := s.deps.Registry.FileByPath(ctx, runID, r.path); f != nil {
			wantHash = f.ContentHash
		}
		prep, probs, err := ed.PrepareDirect(ctx, r.path, wantHash, []byte(r.after))
		if err != nil {
			return failFrom(err, "prepare edit %s: %v", r.path, err)
		}
		if len(probs) > 0 {
			if probs[0].Err != nil {
				return editCommitFailure(probs[0].Err, r.path)
			}
			return failEcho("edit_error", "The edit could not be applied; the text under SOURCE EVIDENCE says why. Fix the cause, re-index if the file changed, and retry.",
				"the edit was refused"+errEvidenceTail, probs[0].Reason)
		}
		prepared = append(prepared, prep)
	}
	if err := ed.Commit(ctx, prepared); err != nil {
		return editCommitFailure(err, results[0].path)
	}
	s.invalidateIndex()
	return s.reply(ctx, req, resp)
}
