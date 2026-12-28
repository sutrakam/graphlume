package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/config"
	devctx "github.com/sutrakam/graphlume/internal/context"
	"github.com/sutrakam/graphlume/internal/graph"

	"github.com/spf13/cobra"
)

func newPromptCmd(g *Global) *cobra.Command {
	var (
		ground    bool
		noGround  bool
		modeStr   string
		maxTokens int
		timeoutMS int
		noDiff    bool
		hookOut   bool
		scopeDir  string
		expand    []string
	)
	cmd := &cobra.Command{
		Use:   "prompt [task]",
		Short: "Opt-in prompt grounding: enrich a short prompt with candidate symbols, tests, and diff scope",
		Long: `Deterministically grounds a raw prompt against the GraphLume code index.

Grounding is off by default. Turn it on with prompt_grounding.enabled: true in
the user config, with --ground, or with GRAPHLUME_PROMPT_GROUNDING=1. When the
sources disagree the environment wins, then the flag, then the user config:
GRAPHLUME_PROMPT_GROUNDING=0 turns it off even with --ground. When grounding is
off the prompt is printed unchanged.

  graphlume prompt --ground "fix payment callback timeout"
  graphlume prompt --no-ground "fix payment callback timeout"
  echo '{"hook_event_name":"UserPromptSubmit","prompt":"fix it"}' | graphlume prompt --hook

Hook mode (--hook) is a Claude Code UserPromptSubmit hook. With no task
argument it reads the hook's JSON from standard input:

  {"hook_event_name": "UserPromptSubmit", "prompt": "fix payment callback timeout", ...}

"prompt" is required; "hook_event_name", when present, must be
UserPromptSubmit; every other field (session_id, cwd, transcript_path, ...) is
ignored. The project is --project, else the working directory, which is the
project when Claude Code runs the hook. Input over 1 MiB is refused, and so is
a terminal: --hook never waits for typing. Input that does not arrive within
3 seconds is an error, not a hang.

It writes one line of JSON to standard output and exits 0:

  {"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","additionalContext":"<graphlume_context ...>"}}

when the prompt was grounded, and {} (no added context) when it was not:
grounding off, nothing matched, or the index could not answer. In the last
case the reason is written to standard error. Unreadable input exits 1 with
the reason on standard error; Claude Code treats that as a non-blocking error,
so the prompt is still sent, without added context.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()

			cfg := g.cfg.PromptGrounding
			if cfg.EnvError != "" {
				return fmt.Errorf("%w: %s", errInvalidArgument, cfg.EnvError)
			}
			if ground && noGround {
				return fmt.Errorf("%w: --ground and --no-ground contradict each other", errInvalidArgument)
			}
			var raw string
			switch {
			case len(args) == 1:
				raw = args[0]
			case hookOut:
				in, err := readHookInput(ctx, cmd.InOrStdin(), hookInputTimeout)
				if err != nil {
					return err
				}
				raw = in
			default:
				return fmt.Errorf("%w: pass the task to ground, or --hook with the hook's JSON on standard input", errInvalidArgument)
			}
			enabled, source := cfg.Resolve(ground, noGround)
			mode := devctx.PromptMode(cfg.Mode)
			if enabled && source == config.GroundingFromFlag && mode == devctx.PromptModeOff {
				// --ground outranks the config's mode: off as well as enabled.
				mode = devctx.PromptModeAuto
			}
			if modeStr != "" {
				mode = devctx.PromptMode(strings.ToLower(strings.TrimSpace(modeStr)))
				switch mode {
				case devctx.PromptModeOff, devctx.PromptModeAuto, devctx.PromptModeAlways:
				default:
					return fmt.Errorf("%w: --mode %q: want off, auto or always", errInvalidArgument, modeStr)
				}
			}
			if maxTokens <= 0 {
				maxTokens = cfg.MaxTokens
			}
			if timeoutMS != 0 && (timeoutMS < config.MinPromptTimeoutMS || timeoutMS > config.MaxPromptTimeoutMS) {
				return fmt.Errorf("%w: --timeout-ms %d: want %d to %d", errInvalidArgument,
					timeoutMS, config.MinPromptTimeoutMS, config.MaxPromptTimeoutMS)
			}
			if timeoutMS == 0 {
				timeoutMS = cfg.TimeoutMS
			}
			includeDiff := cfg.IncludeDiff && !noDiff

			if !enabled || mode == devctx.PromptModeOff {
				spec := devctx.PromptSpec{Grounded: false, Reason: "disabled", RawPrompt: raw}
				return writePromptResult(cmd, g, spec, hookOut)
			}

			s, err := openQuery(ctx, g)
			if err != nil {
				spec := devctx.PromptSpec{Grounded: false, Reason: "index_unavailable", RawPrompt: raw, Error: err.Error()}
				return writePromptResult(cmd, g, spec, hookOut)
			}
			defer s.close()

			timeout := time.Duration(timeoutMS) * time.Millisecond
			if timeout <= 0 {
				timeout = 200 * time.Millisecond
			}
			callCtx, cancelCall := context.WithTimeout(ctx, timeout)
			defer cancelCall()
			var headSHA, builtAtSHA string
			var changes func(context.Context) ([]string, string)
			if run, rerr := s.reg.CurrentRun(ctx); rerr == nil && run != nil {
				builtAtSHA = run.GitRevision
			}
			if g.cfg.RepoRoot != "" {
				// HEAD comes from the git directory, which costs no
				// process. The status runs beside the lookup, with at most
				// half of the budget, so a slow one costs the answer its
				// changed files and never the lookup's time.
				if repo, oerr := acquiregit.Open(g.cfg.RepoRoot); oerr == nil {
					headSHA, _ = repo.HeadSHA(callCtx)
				}
				if includeDiff {
					changes = startTrackedChanges(callCtx, g.cfg.RepoRoot, min(150*time.Millisecond, timeout/2))
				}
			}

			spec, err := devctx.GroundPrompt(callCtx, devctx.NewAssembler(), s.reg, graph.New(s.db), s.runID, devctx.PromptOptions{
				RawPrompt:     raw,
				Enabled:       enabled,
				Mode:          mode,
				MaxTokens:     maxTokens,
				Timeout:       timeout,
				IncludeDiff:   includeDiff,
				ScopeDir:      scopeDir,
				RepoRoot:      g.cfg.RepoRoot,
				HeadSHA:       headSHA,
				BuiltAtSHA:    builtAtSHA,
				Changes:       changes,
				FastColdStart: true,
				Expand:        validExpand(g, raw, expand),
			})
			if err != nil {
				return err
			}
			return writePromptResult(cmd, g, spec, hookOut)
		},
	}
	cmd.Flags().BoolVar(&ground, "ground", false, "Ground this prompt even if the user config leaves grounding off (GRAPHLUME_PROMPT_GROUNDING still wins)")
	cmd.Flags().BoolVar(&noGround, "no-ground", false, "Disable grounding and pass the raw prompt through (GRAPHLUME_PROMPT_GROUNDING still wins)")
	cmd.Flags().StringVar(&modeStr, "mode", "", "Grounding mode: off, auto, or always")
	cmd.Flags().IntVar(&maxTokens, "max-tokens", 0, "Maximum estimated token budget (bytes/4)")
	cmd.Flags().IntVar(&timeoutMS, "timeout-ms", 0, "Maximum grounding budget in milliseconds, 50 to 5000 (default: the user config, else 200)")
	cmd.Flags().BoolVar(&noDiff, "no-diff", false, "Do not include uncommitted git diff files")
	// As a prompt hook, exit 2 means "block the prompt" to Claude Code. Input
	// this command cannot read must never do that, so every failure is exit 1.
	runPrompt := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		err := runPrompt(cmd, args)
		if err != nil && hookOut {
			return newExit(1, err)
		}
		return err
	}
	cmd.Flags().BoolVar(&hookOut, "hook", false, "Emit UserPromptSubmit hook JSON payload")
	cmd.Flags().StringVar(&scopeDir, "scope", "", "Scope candidate symbols to a directory prefix")
	cmd.Flags().StringSliceVar(&expand, "expand", nil, "Identifier names the code may use, comma-separated (at most 12)")
	return cmd
}

// startTrackedChanges starts reading root's changed tracked files, for at
// most limit, and returns what grounding calls for them once its lookup is
// done: it waits for the read until the read ends or ctx does.
func startTrackedChanges(ctx context.Context, root string, limit time.Duration) func(context.Context) ([]string, string) {
	readCtx, cancel := context.WithTimeout(ctx, limit)
	done := make(chan []string, 1)
	go func() {
		defer cancel()
		files, _ := acquiregit.TrackedChanges(readCtx, root)
		done <- files
	}()
	return func(ctx context.Context) ([]string, string) {
		select {
		case files := <-done:
			return files, ""
		case <-ctx.Done():
			return nil, ""
		}
	}
}

// validExpand is the expand terms grounding will search, with what was
// dropped logged rather than printed: standard output is the prompt, or the
// hook's JSON.
func validExpand(g *Global, raw string, terms []string) []string {
	kept, notes := devctx.ValidateExpand(raw, terms)
	for _, n := range notes {
		g.Log().Info(n)
	}
	return kept
}

// hookInputLimit caps the hook's JSON. A prompt is text a person typed; a
// megabyte is far past any of them and short of anything that could hurt.
const hookInputLimit = 1 << 20

// hookInputTimeout bounds the wait for the hook's JSON. Claude Code writes it
// at once; a standard input that stays open and silent is a misconfigured
// hook, and an error says so where a hang would only stall the prompt.
var hookInputTimeout = 3 * time.Second

// hookInput is the part of a UserPromptSubmit hook's JSON this command reads.
type hookInput struct {
	HookEventName string  `json:"hook_event_name"`
	Prompt        *string `json:"prompt"`
}

const userPromptSubmit = "UserPromptSubmit"

// readHookInput reads and validates a UserPromptSubmit hook's JSON from in
// and returns its prompt. It refuses a terminal at once, gives up after
// timeout, and caps the input at hookInputLimit.
func readHookInput(ctx context.Context, in io.Reader, timeout time.Duration) (string, error) {
	if f, ok := in.(*os.File); ok {
		if fi, err := f.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
			return "", fmt.Errorf("%w: --hook reads the hook's JSON from standard input, which is a terminal "+
				"or a device, not a pipe: pipe the JSON in, or pass the task as an argument", errInvalidArgument)
		}
	}
	type result struct {
		data []byte
		err  error
	}
	// Buffered, so the reader can finish and exit after a timeout here.
	done := make(chan result, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(in, hookInputLimit+1))
		done <- result{data, err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var r result
	select {
	case r = <-done:
	case <-timer.C:
		return "", fmt.Errorf("%w: --hook: no input on standard input after %s: "+
			"the hook's JSON must be piped in", errInvalidArgument, timeout)
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if r.err != nil {
		return "", fmt.Errorf("--hook: read standard input: %w", r.err)
	}
	if len(r.data) > hookInputLimit {
		return "", fmt.Errorf("%w: --hook: the input is over %d bytes", errInvalidArgument, hookInputLimit)
	}
	if len(bytes.TrimSpace(r.data)) == 0 {
		return "", fmt.Errorf("%w: --hook: standard input is empty; the hook's JSON must be piped in", errInvalidArgument)
	}
	var hi hookInput
	if err := json.Unmarshal(r.data, &hi); err != nil {
		return "", fmt.Errorf("%w: --hook: standard input is not the hook's JSON: %w", errInvalidArgument, err)
	}
	if hi.HookEventName != "" && hi.HookEventName != userPromptSubmit {
		return "", fmt.Errorf("%w: --hook answers %s, not %q", errInvalidArgument, userPromptSubmit, hi.HookEventName)
	}
	if hi.Prompt == nil {
		return "", fmt.Errorf("%w: --hook: the hook's JSON has no \"prompt\" field", errInvalidArgument)
	}
	return *hi.Prompt, nil
}

func writePromptResult(cmd *cobra.Command, g *Global, spec devctx.PromptSpec, hookOut bool) error {
	out := cmd.OutOrStdout()
	// A lookup that failed is reported, not swallowed. Under --json it is in
	// the document's error field; otherwise it goes to standard error, where
	// it cannot be mistaken for the prompt or the hook's output.
	if spec.Error != "" && (hookOut || !g.JSON) {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "graphlume prompt: not grounded (%s): %s\n", spec.Reason, spec.Error)
	}
	if hookOut {
		b, err := spec.HookPayload()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, string(b))
		return err
	}
	if g.JSON {
		return emitJSON(out, spec)
	}
	if !spec.Grounded {
		_, err := fmt.Fprintln(out, spec.RawPrompt)
		return err
	}
	_, err := fmt.Fprintf(out, "%s\n\n%s\n", spec.GroundedPrompt, spec.RawPrompt)
	return err
}
