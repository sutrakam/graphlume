package mcp

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/gitexec"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// historyCommit is one commit that touched a symbol's lines.
type historyCommit struct {
	Hash    string
	Author  string
	Date    string
	Subject string
}

const (
	historyDefaultLimit = 10
	historyMaxLimit     = 50
	historyTimeout      = 15 * time.Second
)

// historyFieldSep separates the fields of one git log record. A unit
// separator cannot appear in an author name or subject git prints on one line.
const historyFieldSep = "\x1f"

// symbolHistory lists the commits that changed lines start..end of path, newest
// first, at most limit of them. It is `git log -L`, so it follows the span
// through the file's earlier versions rather than the span's current numbers.
func symbolHistory(ctx context.Context, root, path string, start, end, limit int) ([]historyCommit, error) {
	if root == "" {
		return nil, errors.New("no repository root")
	}
	clean := filepath.ToSlash(filepath.Clean(path))
	if clean == "." || filepath.IsAbs(path) || clean == ".." || strings.HasPrefix(clean, "../") {
		return nil, fmt.Errorf("path %q is not inside the repository", path)
	}
	if start < 1 || end < start {
		return nil, fmt.Errorf("line span %d-%d is not valid", start, end)
	}
	ctx, cancel := context.WithTimeout(ctx, historyTimeout)
	defer cancel()
	cmd := gitexec.Command(ctx, root, "log", "--no-color", "--no-patch", "-s",
		fmt.Sprintf("-n%d", limit),
		"--format=%H"+historyFieldSep+"%an"+historyFieldSep+"%aI"+historyFieldSep+"%s",
		fmt.Sprintf("-L%d,%d:%s", start, end, clean))
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git log -L: %w", err)
	}
	var commits []historyCommit
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.SplitN(strings.TrimSpace(line), historyFieldSep, 4)
		if len(f) != 4 {
			continue
		}
		commits = append(commits, historyCommit{Hash: f[0], Author: f[1], Date: f[2], Subject: f[3]})
	}
	return commits, nil
}

type symbolHistoryArgs struct {
	Name  string `json:"name" jsonschema:"Symbol whose commit history to list."`
	Path  string `json:"path,omitempty" jsonschema:"File path to disambiguate symbol."`
	Line  int    `json:"line,omitempty" jsonschema:"Line number to disambiguate symbol."`
	Limit int    `json:"limit,omitempty" jsonschema:"Maximum commits to return (default 10, at most 50)."`
}

// symbolHistoryAnswer answers 'history': the commits that touched the symbol's
// span, from git, with the span as the index has it now.
func (s *Server) symbolHistoryAnswer(ctx context.Context, req *sdk.CallToolRequest, args symbolHistoryArgs) (*sdk.CallToolResult, *Response, error) {
	name := strings.TrimSpace(args.Name)
	if name == "" {
		return failWith("invalid_argument", "Pass name: the symbol whose history you want.", "name is required")
	}
	limit := args.Limit
	switch {
	case limit <= 0:
		limit = historyDefaultLimit
	case limit > historyMaxLimit:
		limit = historyMaxLimit
	}
	sel, sc, scResp := s.selectSymbol(ctx, req, symbolQuery{Tool: "history", Param: "name", PathParam: "path", LineParam: "line",
		Name: name, Path: args.Path, Line: args.Line})
	if sc != nil {
		return sc, scResp, nil
	}
	t := sel.Target
	root := s.deps.Config.RepoRoot
	if root == "" {
		return failWith("unsupported", "Run graphlume from a repository to read its history.", "no repository root is configured")
	}
	end := t.EndLine
	if end < t.StartLine {
		end = t.StartLine
	}
	resp := &Response{IndexRevision: sel.RunID, IndexStatus: sel.Status}
	commits, err := symbolHistory(ctx, root, t.FilePath, t.StartLine, end, limit)
	if err != nil {
		// A repository without git history is an answer, not a failure: say
		// that nothing could be read, so it is not taken for "never changed".
		resp.Summary = fmt.Sprintf("History of %s (%s:%d-%d) is unavailable: git could not read it.", t.Name, t.FilePath, t.StartLine, end)
		resp.Notes = append(resp.Notes, "The directory may not be a git repository or the file may be untracked. "+
			"This is not evidence the symbol never changed.")
		return s.reply(ctx, req, resp)
	}
	for _, c := range commits {
		resp.Items = append(resp.Items, Item{
			Kind:    "commit",
			Name:    c.Hash[:min(len(c.Hash), 12)],
			Path:    t.FilePath,
			Line:    t.StartLine,
			Source:  "git",
			Why:     fmt.Sprintf("changed lines %d-%d of %s as of its committed history", t.StartLine, end, t.FilePath),
			Excerpt: c.Date + "  " + c.Author + "  " + c.Subject,
		})
	}
	if len(commits) == 0 {
		resp.Summary = fmt.Sprintf("No commits found for %s (%s:%d-%d).", t.Name, t.FilePath, t.StartLine, end)
		resp.Notes = append(resp.Notes, "A file not yet committed has no history; uncommitted edits are not listed.")
	} else {
		resp.Summary = fmt.Sprintf("%d commit(s) touched %s (%s:%d-%d), newest first.", len(commits), t.Name, t.FilePath, t.StartLine, end)
	}
	resp.Notes = append(resp.Notes, "History follows the symbol's CURRENT line span back through the file's versions (git log -L); "+
		"it is from git, not the index, and can miss a move to another file.")
	return s.reply(ctx, req, resp)
}
