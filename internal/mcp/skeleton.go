package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/slice"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type skeletonArgs struct {
	Path string `json:"path" jsonschema:"File to skeletonize, relative to the repository root (an absolute path inside the root is accepted). Implementation bodies are pruned; signatures, types and doc comments are kept. Files outside the repository, files under .graphlume/ or .git/, credential files and files over index.max_file_bytes are refused."`
}

func (s *Server) registerSkeleton(allowed map[string]bool) {
	addTool(s, allowed, &sdk.Tool{
		Name:        "skeleton",
		Description: toolDescriptions()["skeleton"],
	}, s.runSkeleton)
}

// runSkeleton answers as outline does: skeleton is the old name of outline,
// kept for one release. Only when the project has no committed index does it
// fall back to reading the working tree, which outline cannot do.
func (s *Server) runSkeleton(ctx context.Context, call *sdk.CallToolRequest, args skeletonArgs) (*sdk.CallToolResult, *Response, error) {
	if s.deps.Registry != nil {
		if _, _, err := s.currentRun(ctx); err == nil {
			// The alias is counted under its own name: what outline reports
			// as signature-only is, asked for as skeleton, a skeleton.
			before := int64(0)
			if sc := scratchFrom(ctx); sc != nil {
				before = sc.replaced.signatures
			}
			res, resp, err := s.getFileOutline(ctx, call, fileOutlineArgs{Path: args.Path})
			if sc := scratchFrom(ctx); sc != nil {
				sc.replaced.skeletons += sc.replaced.signatures - before
				sc.replaced.signatures = before
			}
			return res, resp, err
		}
	}
	return s.skeletonFromTree(ctx, call, args)
}

func (s *Server) skeletonFromTree(ctx context.Context, call *sdk.CallToolRequest, args skeletonArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Path) == "" {
		return failWith("invalid_argument",
			"Pass a file path to skeletonize.",
			"path must not be empty")
	}

	// The path is untrusted: contained to the repository, capped in size and
	// read through os.Root. See readRepoFile.
	f, err := s.readRepoFile(args.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return failEcho("not_found", "Pass the path of a file in the repository, relative to its root.",
				"skeleton: no such file"+errEvidenceTail, err.Error())
		}
		return failEcho("invalid_argument",
			"Pass a path relative to the repository root that stays inside it, then call skeleton again.",
			"skeleton: the path is not readable"+errEvidenceTail, err.Error())
	}
	// A credentials file is never served, pruned or not: a skeleton of a .env
	// is the .env, since unknown formats pass through almost verbatim.
	if f.isSecretBearing() {
		return failWith("invalid_argument",
			"Environment, key and credential files are never served; name a source file instead.",
			"skeleton: %s is a credentials file; its contents are never served", f.Rel)
	}

	res, err := slice.SkeletonFile(f.Rel, f.Src)
	if err != nil {
		return failFrom(err, "skeletonize %s: %v", f.Rel, err)
	}

	noteReplaced(ctx, replacedSkeleton, int64(res.OriginalBytes-res.SkeletonBytes))
	summary := fmt.Sprintf("Skeleton for %s: %d bytes -> %d bytes (%.1f%% reduction, %d bodies pruned)",
		res.FilePath, res.OriginalBytes, res.SkeletonBytes, res.ReductionPct, res.TruncatedBodies)

	item := Item{
		Kind:    "skeleton",
		Path:    res.FilePath,
		Excerpt: f.maskValues(res.Content),
		Why:     summary,
	}

	// The skeleton is read from the file on disk, not from the index; the
	// run is still named, so the provenance line describes the index that
	// exists instead of claiming there is none.
	var runID int64
	status := "absent"
	if s.deps.Registry != nil {
		runID, status, _ = s.currentRun(ctx)
	}
	prov := s.provenanceFor(ctx, runID)
	if prov != nil {
		prov.Caveat = "The skeleton is read from the file in the working tree as it is now, not from the index. " + prov.Caveat
	}
	return s.reply(ctx, call, &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       summary,
		Items:         []Item{item},
		Provenance:    prov,
		wholeExcerpt:  true,
	})
}
