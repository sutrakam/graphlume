package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/security"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type precheckArgs struct {
	FilePath        string `json:"file_path" jsonschema:"File path being modified, relative to the repository root (e.g. 'internal/pay/handler.go'). Its extension chooses the checker."`
	ProposedContent string `json:"proposed_content" jsonschema:"The complete proposed file content, checked in memory; nothing is written to disk."`
}

func (s *Server) registerPrecheck(allowed map[string]bool) {
	addTool(s, allowed, &sdk.Tool{
		Name:        "precheck",
		Description: toolDescriptions()["precheck"],
	}, s.runPrecheck)
}

func (s *Server) runPrecheck(ctx context.Context, call *sdk.CallToolRequest, args precheckArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.FilePath) == "" {
		return failWith("invalid_argument", "Pass a file path to check.", "file_path must not be empty")
	}

	// Nothing is read from disk here, but the path is echoed and chooses the
	// checker, and the content is parsed in memory: hold both to the limits a
	// read would meet, so a name outside the repository or a content bomb is
	// refused before any work.
	if root := s.deps.Config.RepoRoot; root != "" {
		if _, err := security.ValidatePath(root, repoRelative(root, args.FilePath)); err != nil {
			return failEcho("invalid_argument",
				"Pass a path relative to the repository root that stays inside it.",
				"file_path is not a readable path inside the repository"+errEvidenceTail, repoFileError(err, s.maxServedFileBytes()).Error())
		}
	}
	if limit := s.maxServedFileBytes(); int64(len(args.ProposedContent)) > limit {
		return failWith("invalid_argument", "Pass content no larger than index.max_file_bytes.",
			"proposed_content is %d bytes, over the %d-byte limit", len(args.ProposedContent), limit)
	}

	res := s.prechecker.Check(ctx, args.FilePath, args.ProposedContent)

	var summary string
	switch {
	case res.Passed == nil:
		summary = fmt.Sprintf("Precheck for %s: unverified (%s). Nothing here checks this language, "+
			"so this is not a pass: check it with the project's own compiler or linter.", args.FilePath, res.Reason)
	case *res.Passed:
		summary = fmt.Sprintf("Precheck for %s: no errors from %s (%s).", args.FilePath, res.Verifier, res.Scope)
	default:
		summary = fmt.Sprintf("Precheck for %s: %d diagnostic(s) from %s (%s).", args.FilePath, len(res.Diagnostics), res.Verifier, res.Scope)
	}

	items := make([]Item, 0, len(res.Diagnostics))
	for _, d := range res.Diagnostics {
		items = append(items, Item{
			Path: args.FilePath,
			Line: d.Line,
			Why:  fmt.Sprintf("[%s] %s (column %d)", d.Severity, d.Message, d.Column),
		})
	}
	return s.reply(ctx, call, &Response{
		Summary:  summary,
		Items:    items,
		Precheck: &res,
	})
}
