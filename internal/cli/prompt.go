package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"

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
	)
	cmd := &cobra.Command{
		Use:   "prompt <task>",
		Short: "Opt-in prompt grounding: enrich a short prompt with exact symbols, tests, and diff scope",
		Long: `Deterministically grounds a raw prompt against the GraphLume code index.

Grounding is off by default. Turn it on with prompt_grounding.enabled: true in
the user config, with --ground, or with GRAPHLUME_PROMPT_GROUNDING=1. When the
sources disagree the environment wins, then the flag, then the user config:
GRAPHLUME_PROMPT_GROUNDING=0 turns it off even with --ground. When grounding is
off the prompt is printed unchanged.

  graphlume prompt --ground "fix payment callback timeout"
  graphlume prompt --hook "fix payment callback timeout"
  graphlume prompt --no-ground "fix payment callback timeout"`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			raw := args[0]

			cfg := g.cfg.PromptGrounding
			if ground && noGround {
				return fmt.Errorf("%w: --ground and --no-ground contradict each other", errInvalidArgument)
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
			if timeoutMS <= 0 {
				timeoutMS = cfg.TimeoutMS
			}
			includeDiff := cfg.IncludeDiff && !noDiff

			if !enabled || mode == devctx.PromptModeOff {
				spec := devctx.PromptSpec{Grounded: false, Reason: "disabled", RawPrompt: raw}
				return writePromptResult(cmd, g, spec, hookOut)
			}

			s, err := openQuery(ctx, g)
			if err != nil {
				spec := devctx.PromptSpec{Grounded: false, Reason: "index_unavailable", RawPrompt: raw}
				return writePromptResult(cmd, g, spec, hookOut)
			}
			defer s.close()

			var headSHA, builtAtSHA, dirtyFP string
			var diffFiles []string
			if run, rerr := s.reg.CurrentRun(ctx); rerr == nil && run != nil {
				builtAtSHA = run.GitRevision
			}
			if g.cfg.RepoRoot != "" {
				gitCtx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
				if out, gerr := exec.CommandContext(gitCtx, "git", "-C", g.cfg.RepoRoot, "rev-parse", "HEAD").Output(); gerr == nil {
					headSHA = strings.TrimSpace(string(out))
				}
				if includeDiff {
					if out, gerr := exec.CommandContext(gitCtx, "git", "-C", g.cfg.RepoRoot, "status", "--porcelain=v1").Output(); gerr == nil {
						dirtyFP = string(out)
						for _, ln := range strings.Split(strings.TrimSpace(dirtyFP), "\n") {
							if len(ln) > 3 {
								diffFiles = append(diffFiles, strings.TrimSpace(ln[3:]))
							}
						}
					}
				}
				cancel()
			}

			spec, err := devctx.GroundPrompt(ctx, devctx.NewAssembler(), s.reg, graph.New(s.db), s.runID, devctx.PromptOptions{
				RawPrompt:        raw,
				Enabled:          enabled,
				Mode:             mode,
				MaxTokens:        maxTokens,
				Timeout:          time.Duration(timeoutMS) * time.Millisecond,
				IncludeDiff:      includeDiff,
				HookFormat:       hookOut,
				ScopeDir:         scopeDir,
				RepoRoot:         g.cfg.RepoRoot,
				HeadSHA:          headSHA,
				BuiltAtSHA:       builtAtSHA,
				DirtyFingerprint: dirtyFP,
				DiffFiles:        diffFiles,
				FastColdStart:    true,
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
	cmd.Flags().IntVar(&timeoutMS, "timeout-ms", 0, "Maximum grounding budget in milliseconds")
	cmd.Flags().BoolVar(&noDiff, "no-diff", false, "Do not include uncommitted git diff files")
	cmd.Flags().BoolVar(&hookOut, "hook", false, "Emit UserPromptSubmit hook JSON payload")
	cmd.Flags().StringVar(&scopeDir, "scope", "", "Scope candidate symbols to a directory prefix")
	return cmd
}

func writePromptResult(cmd *cobra.Command, g *Global, spec devctx.PromptSpec, hookOut bool) error {
	out := cmd.OutOrStdout()
	if hookOut {
		b, err := spec.HookPayload()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, string(b))
		return err
	}
	if g.JSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(spec)
	}
	if !spec.Grounded {
		_, err := fmt.Fprintln(out, spec.RawPrompt)
		return err
	}
	_, err := fmt.Fprintf(out, "%s\n\n%s\n", spec.GroundedPrompt, spec.RawPrompt)
	return err
}
