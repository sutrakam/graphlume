package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/slice"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type skeletonArgs struct {
	Path string `json:"path" jsonschema:"File path to skeletonize (relative to repo root or absolute). Prunes implementation bodies to achieve 70-90% token reduction while preserving signatures, types, and comments."`
}

func (s *Server) registerSkeleton(allowed map[string]bool) {
	addTool(s, allowed, &sdk.Tool{
		Name:        "skeleton",
		Description: toolDescriptions()["skeleton"],
	}, s.runSkeleton)
}

func (s *Server) runSkeleton(ctx context.Context, call *sdk.CallToolRequest, args skeletonArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Path) == "" {
		return failWith("invalid_argument",
			"Pass a file path to skeletonize.",
			"path must not be empty")
	}

	repoRoot := s.deps.Config.RepoRoot
	fullPath := args.Path
	if !filepath.IsAbs(fullPath) && repoRoot != "" {
		fullPath = filepath.Join(repoRoot, fullPath)
	}

	src, err := os.ReadFile(fullPath)
	if err != nil {
		return failFrom(err, "read file %s: %v", args.Path, err)
	}

	res, err := slice.SkeletonFile(args.Path, src)
	if err != nil {
		return failFrom(err, "skeletonize %s: %v", args.Path, err)
	}

	summary := fmt.Sprintf("Skeleton for %s: %d bytes -> %d bytes (%.1f%% reduction, %d bodies pruned)",
		res.FilePath, res.OriginalBytes, res.SkeletonBytes, res.ReductionPct, res.TruncatedBodies)

	item := Item{
		Kind:    "skeleton",
		Path:    res.FilePath,
		Excerpt: res.Content,
		Why:     summary,
	}

	return s.reply(ctx, call, &Response{
		Summary: summary,
		Items:   []Item{item},
	})
}
