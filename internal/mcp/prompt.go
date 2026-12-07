package mcp

import (
	"context"
	"errors"
	"strings"
	"time"

	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/compile"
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
	Contract    bool   `json:"contract,omitempty" jsonschema:"Also return a compact task contract (the task and the grounded definitions as its scope) to save and pass back to 'graphlume verify --contract' after the change. Default false."`

	expandArg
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
		// No index, or the first one still building, is the same recoverable
		// state every tool answers with its next step (noRun); any other
		// failure leaves the prompt ungrounded.
		if errors.Is(err, errNotIndexed) || errors.Is(err, errIndexing) {
			return s.noRun(ctx, call, err)
		}
		return s.reply(ctx, call, &Response{Summary: "Prompt grounding skipped: index unavailable."})
	}
	expand, expandNotes := devctx.ValidateExpand(args.Task, args.Expand)

	start := time.Now()
	callCtx, cancelCall := context.WithTimeout(ctx, timeout)
	defer cancelCall()
	// Within the grounding budget and alongside it: which grounded or
	// changed files a sibling worktree edits. Not read when grounding is off.
	siblings := func() acquiregit.SiblingEdits { return acquiregit.SiblingEdits{} }
	if pg.Enabled && mode != devctx.PromptModeOff {
		siblings = s.startSiblingCheck(callCtx)
	}
	var builtAtSHA string
	if run, rerr := s.deps.Registry.CurrentRun(ctx); rerr == nil && run != nil {
		builtAtSHA = run.GitRevision
	}
	// HEAD comes from the git directory, which costs no process. The status
	// starts now and runs beside the lookup; once the lookup is done the
	// answer waits for it only until git's share of the budget is spent (at
	// most half of it), then lists what the last finished read found.
	var headSHA string
	var changes func(context.Context) ([]string, string)
	if s.deps.Config.RepoRoot != "" {
		headSHA = s.headSHA(callCtx)
	}
	if includeDiff && s.deps.Config.RepoRoot != "" {
		read := s.worktree.begin()
		gitDone := start.Add(min(150*time.Millisecond, timeout/2))
		changes = func(ctx context.Context) ([]string, string) {
			return s.worktree.changes(ctx, read, start, gitDone)
		}
	}

	spec, err := devctx.GroundPrompt(callCtx, s.assembler, s.deps.Registry, s.deps.Graph, runID, devctx.PromptOptions{
		RawPrompt:   args.Task,
		Enabled:     pg.Enabled,
		Mode:        mode,
		MaxTokens:   maxTokens,
		Timeout:     timeout,
		IncludeDiff: includeDiff,
		ScopeDir:    args.ScopeDir,
		RepoRoot:    s.deps.Config.RepoRoot,
		HeadSHA:     headSHA,
		BuiltAtSHA:  builtAtSHA,
		Changes:     changes,
		// The same indexed lookups the CLI and the hook use: exact names,
		// then file text. The full context assembler walks the call graph
		// and does not finish inside a grounding budget on a large index
		// (0 of 200 prompts grounded within 200 ms on 17,700 files).
		FastColdStart: true,
		Semantic:      s.deps.PackSemantic,
		Expand:        expand,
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
		Notes:         append(promptNotes(spec), expandNotes...),
	}
	if args.Contract {
		resp.Contract = compactContract(args.Task, spec)
		if resp.Contract == nil {
			resp.Notes = append(resp.Notes, "No contract: nothing was grounded, so there is no scope to state.")
		}
	}
	files := append([]string(nil), spec.DiffFiles...)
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

// compactContract is the contract a grounded prompt states: the task as its
// intent and the grounded definitions as its scope. It is stateless: the
// agent keeps it and passes it back to `graphlume verify --contract`, which
// checks the change against that scope. It carries no blast radius, tests or
// exclusions, and says so; `graphlume compile` produces a full contract. nil
// when nothing was grounded.
func compactContract(task string, spec devctx.PromptSpec) *compile.Contract {
	if !spec.Grounded || len(spec.Symbols) == 0 {
		return nil
	}
	c := &compile.Contract{
		Intent: task,
		Unknowns: []string{
			"Compact contract from prompt grounding: its scope is the grounded definitions only, with no blast radius, " +
				"tests or exclusions. 'graphlume compile' produces a full contract.",
		},
	}
	for _, sym := range spec.Symbols {
		why := "grounded for the task by name or file text"
		if sym.DiscoveryMode != "" {
			why = "found for the task by " + sym.DiscoveryMode
		}
		c.Scope = append(c.Scope, compile.ScopeItem{Path: sym.File, Symbol: sym.Name, Why: why})
	}
	return c
}
