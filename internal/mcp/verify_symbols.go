package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/internal/verify"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type verifySymbolsArgs struct {
	FilePath        string `json:"file_path" jsonschema:"File path being modified (e.g. 'internal/pay/handler.go')."`
	ProposedContent string `json:"proposed_content" jsonschema:"Proposed replacement or new file content to verify in-memory before writing to disk."`
}

func (s *Server) registerVerifySymbols(allowed map[string]bool) {
	addTool(s, allowed, &sdk.Tool{
		Name:        "verify_symbols",
		Description: toolDescriptions()["verify_symbols"],
	}, s.runVerifySymbols)
}

func (s *Server) runVerifySymbols(ctx context.Context, call *sdk.CallToolRequest, args verifySymbolsArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.FilePath) == "" {
		return failWith("invalid_argument", "Pass a file path to verify.", "file_path must not be empty")
	}

	// Nothing is read from disk here, but the path is echoed and chooses the
	// checker, and the content is parsed in memory: hold both to the limits a
	// read would meet, so a name outside the repository or a content bomb is
	// refused before any work.
	if root := s.deps.Config.RepoRoot; root != "" {
		if _, err := security.ValidatePath(root, repoRelative(root, args.FilePath)); err != nil {
			return failWith("invalid_argument",
				"Pass a path relative to the repository root that stays inside it.",
				"file_path: %v", repoFileError(err, s.maxServedFileBytes()))
		}
	}
	if limit := s.maxServedFileBytes(); int64(len(args.ProposedContent)) > limit {
		return failWith("invalid_argument", "Pass content no larger than index.max_file_bytes.",
			"proposed_content is %d bytes, over the %d-byte limit", len(args.ProposedContent), limit)
	}

	checker := verify.NewPreWriteChecker()
	res := checker.VerifySymbols(ctx, args.FilePath, args.ProposedContent)

	summary := fmt.Sprintf("Pre-write verification for %s: passed=%t (verifier=%s, %d diagnostics, %d ms)",
		args.FilePath, res.Passed, res.Verifier, len(res.Diagnostics), res.LatencyMs)

	var items []Item
	for _, d := range res.Diagnostics {
		items = append(items, Item{
			Path: args.FilePath,
			Line: d.Line,
			Why:  fmt.Sprintf("[%s] %s", d.Severity, d.Message),
		})
	}

	return s.reply(ctx, call, &Response{
		Summary: summary,
		Items:   items,
	})
}
