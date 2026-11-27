package mcp

import (
	"context"
	"strings"
	"time"

	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type promptArgs struct {
	Task        string `json:"task" jsonschema:"Raw user prompt or task description to ground against the code index."`
	Mode        string `json:"mode,omitempty" jsonschema:"Grounding mode: 'off', 'auto', or 'always'. Defaults to user configuration."`
	MaxTokens   int    `json:"max_tokens,omitempty" jsonschema:"Estimated token budget (bytes/4) for grounded context. Default 1200."`
	IncludeDiff *bool  `json:"include_diff,omitempty" jsonschema:"Include uncommitted git diff file names when grounding. Default true."`
	ScopeDir    string `json:"scope_dir,omitempty" jsonschema:"Optional directory prefix to scope candidate symbols and tests."`
}

func (s *Server) registerPrompt(allowed map[string]bool) {
	if s.deps.Graph == nil {
		return
	}
	addTool(s, allowed, &sdk.Tool{
		Name:        "prompt",
		Description: toolDescriptions()["prompt"],
	}, s.runPromptGrounding)
}

func (s *Server) runPromptGrounding(ctx context.Context, call *sdk.CallToolRequest, args promptArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Task) == "" {
		return failWith("invalid_argument",
			"Pass a non-empty task string to ground.",
			"task must not be empty")
	}

	pg := s.deps.Config.PromptGrounding
	if pg.EnvError != "" {
		return failWith("invalid_argument",
			"The server's environment sets "+config.PromptGroundingEnv+" to something that is not a yes or a no. "+
				"Set it to 1 or 0, or unset it, and restart the server; calling again unchanged will fail identically.",
			"prompt grounding is refused: %s", pg.EnvError)
	}
	mode := devctx.PromptMode(pg.Mode)
	if args.Mode != "" {
		mode = devctx.PromptMode(strings.ToLower(strings.TrimSpace(args.Mode)))
		switch mode {
		case devctx.PromptModeOff, devctx.PromptModeAuto, devctx.PromptModeAlways:
		default:
			return failWith("invalid_argument", "Pass mode as 'off', 'auto', or 'always'.", "invalid mode %q", args.Mode)
		}
	}

	maxTokens := pg.MaxTokens
	if args.MaxTokens > 0 {
		maxTokens = args.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = 1200
	}
	timeout := time.Duration(pg.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 200 * time.Millisecond
	}
	includeDiff := pg.IncludeDiff
	if args.IncludeDiff != nil {
		includeDiff = *args.IncludeDiff
	}

	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.reply(ctx, call, &Response{Summary: "Prompt grounding skipped: index unavailable."})
	}

	callCtx, cancelCall := context.WithTimeout(ctx, timeout)
	defer cancelCall()
	// Within the grounding budget and alongside it: which grounded or
	// changed files a sibling worktree edits. Not read when grounding is off.
	siblings := func() acquiregit.SiblingEdits { return acquiregit.SiblingEdits{} }
	if pg.Enabled && mode != devctx.PromptModeOff {
		siblings = s.startSiblingCheck(callCtx)
	}
	var headSHA, builtAtSHA, dirtyFP string
	var diffFiles []string
	if run, rerr := s.deps.Registry.CurrentRun(ctx); rerr == nil && run != nil {
		builtAtSHA = run.GitRevision
	}
	if s.deps.Config.RepoRoot != "" {
		// git and the lookup share one budget: git gets at most half of
		// it, and this caller stops waiting for the lookup when the whole
		// budget is spent, so a fallback answers within the configured
		// timeout instead of after git's time plus the lookup's.
		gitCtx, cancel := context.WithTimeout(callCtx, min(150*time.Millisecond, timeout/2))
		headSHA, diffFiles, dirtyFP = acquiregit.GroundingState(gitCtx, s.deps.Config.RepoRoot, includeDiff)
		cancel()
	}

	spec, err := devctx.GroundPrompt(callCtx, s.assembler, s.deps.Registry, s.deps.Graph, runID, devctx.PromptOptions{
		RawPrompt:        args.Task,
		Enabled:          pg.Enabled,
		Mode:             mode,
		MaxTokens:        maxTokens,
		Timeout:          timeout,
		IncludeDiff:      includeDiff,
		ScopeDir:         args.ScopeDir,
		RepoRoot:         s.deps.Config.RepoRoot,
		HeadSHA:          headSHA,
		BuiltAtSHA:       builtAtSHA,
		DirtyFingerprint: dirtyFP,
		DiffFiles:        diffFiles,
		// The same indexed lookups the CLI and the hook use: exact names,
		// then file text. The full context assembler walks the call graph
		// and does not finish inside a grounding budget on a large index
		// (0 of 200 prompts grounded within 200 ms on 17,700 files).
		FastColdStart: true,
		Semantic:      s.deps.PackSemantic,
	})
	if err != nil {
		return failFrom(err, "prompt grounding failed: %v", err)
	}

	items := make([]Item, 0, len(spec.Symbols))
	for _, sym := range spec.Symbols {
		items = append(items, Item{
			Name:       sym.Name,
			Path:       sym.File,
			Line:       sym.StartLine,
			Confidence: sym.Confidence,
			Why:        "grounded candidate",

			DiscoveryMode: sym.DiscoveryMode,
		})
	}
	summary := spec.GroundedPrompt
	if !spec.Grounded {
		summary = fmtPromptNotGrounded(spec)
	}
	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       summary,
		Items:         items,
		Notes:         promptNotes(spec),
	}
	files := append([]string(nil), diffFiles...)
	for _, sym := range spec.Symbols {
		files = append(files, sym.File)
	}
	applySiblingAdvisory(resp, siblings(), files)
	return s.reply(ctx, call, resp)
}

func fmtPromptNotGrounded(spec devctx.PromptSpec) string {
	if spec.Reason == "disabled" {
		return "Prompt returned unmodified (disabled): prompt grounding is off. " +
			"The user turns it on with prompt_grounding.enabled: true in the user config " +
			"or GRAPHLUME_PROMPT_GROUNDING=1."
	}
	return "Prompt returned unmodified (" + spec.Reason + ")."
}

func promptNotes(spec devctx.PromptSpec) []string {
	var notes []string
	if spec.StaleWarning != "" {
		notes = append(notes, spec.StaleWarning)
	}
	return notes
}
