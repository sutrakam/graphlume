package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/dx"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type taskScopeArgs struct {
	Task string `json:"task" jsonschema:"Task description, issue statement, or feature goal to scope into candidate files, risk tier, implicit conventions, and recommended tests."`
}

func (s *Server) registerTaskScope(allowed map[string]bool) {
	if s.deps.Graph == nil {
		return
	}
	addTool(s, allowed, &sdk.Tool{
		Name:        "scope",
		Description: toolDescriptions()["scope"],
	}, s.runTaskScope)
}

func (s *Server) runTaskScope(ctx context.Context, call *sdk.CallToolRequest, args taskScopeArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Task) == "" {
		return failWith("invalid_argument", "Pass a task description to scope.", "task must not be empty")
	}

	runID, _, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, call, err)
	}

	files, err := s.deps.Registry.Files(ctx, runID)
	if err != nil {
		return failFrom(err, "read files: %v", err)
	}

	candidatePaths := make([]string, len(files))
	for i, f := range files {
		candidatePaths[i] = f.Path
	}

	brief := dx.ScopeTask(dx.ScopeOptions{
		Task:           args.Task,
		CandidateFiles: candidatePaths,
	})

	summary := fmt.Sprintf("Scope brief: %s (%d entry files, %d do-not-read, %d tests)",
		brief.RiskTier, len(brief.EntryFiles), len(brief.DoNotRead), len(brief.RecommendedTests))

	var items []Item
	for _, ef := range brief.EntryFiles {
		items = append(items, Item{
			Path: ef,
			Why:  "entry file",
		})
	}

	var notes []string
	if len(brief.DoNotRead) > 0 {
		notes = append(notes, "Do not read: "+strings.Join(brief.DoNotRead, ", "))
	}
	if len(brief.Conventions) > 0 {
		notes = append(notes, "Conventions: "+strings.Join(brief.Conventions, "; "))
	}

	return s.reply(ctx, call, &Response{
		Summary: summary,
		Items:   items,
		Notes:   notes,
	})
}
