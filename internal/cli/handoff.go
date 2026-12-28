package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/mcp"

	"github.com/spf13/cobra"
)

func newHandoffCmd(g *Global) *cobra.Command {
	var (
		base   string
		budget int
		goal   string
		fromPR string
		client string
	)
	cmd := &cobra.Command{
		Use:   "handoff",
		Short: "Generate a deterministic, token-budgeted session handoff capsule",
		Long: `Builds a factual handoff capsule from the working tree's git diff and the
index: the indexed definitions it changed (deleted ones first), their direct
callers split into compiler-proven (exact) and inferred, the tests to run,
changes no indexed definition covers, and every changed file.

Lines are mapped onto definitions only when the diff is against the revision
the index was built at (the default base). A file the index holds as
committed is mapped on the diff's old side; one it already holds edited (serve
--check-edits, watch, or an index run over the edits) on the working tree's
side, and the capsule says aligned_to_working_tree. Against any other base, or
over an index holding other content, it says line_mapping_unaligned and lists
files only. An empty caller or test
section is unresolved, not absent. The text fits --budget (bytes/4); --json
carries the complete lists under "handoff".

  graphlume handoff
  graphlume handoff --budget 3000 --goal "refactor auth middleware"
  graphlume handoff --json
  graphlume handoff --from-pr 42 --client cursor
  graphlume handoff --from-pr diff --client codex

--from-pr renders a task brief (findings, graph context, tests) instead of a
capsule: a pull request number (its head must be fetched as
refs/pull/<n>/head) or "diff" for the working tree. --client picks the
format: claude-code (default), cursor or codex.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			args := map[string]any{}
			if base != "" {
				args["base"] = base
			}
			// Forwarded whenever it was given, so the tool's range check sees
			// every value; 0 is the tool's "not given", so it is refused here.
			if cmd.Flags().Changed("budget") {
				if budget < 100 || budget > 20000 {
					return fmt.Errorf("%w: budget %d is out of range: pass --budget from 100 to 20000, or leave it out for %d",
						errInvalidArgument, budget, mcp.HandoffDefaultBudget)
				}
				args["budget"] = budget
			}
			if goal != "" {
				args["goal"] = goal
			}
			if fromPR != "" {
				args["from_pr"] = fromPR
			}
			if client != "" {
				args["client"] = client
			}
			payload, err := json.Marshal(args)
			if err != nil {
				return err
			}
			srv, closeServer, err := openAgentServer(ctx, g, agentServerOptions{
				Profile: config.MCPFull,
				// The same tree gives the same bytes only when the answer does
				// not depend on how fast the disk comparison and git were.
				WaitForDisk:      true,
				OneShot:          true,
				HandoffGitBudget: handoffCommandGitBudget,
			})
			if err != nil {
				return err
			}
			defer closeServer()
			inv, err := srv.NewInvoker(ctx, "cli")
			if err != nil {
				return err
			}
			defer func() { _ = inv.Close() }()

			res, err := inv.Call(ctx, "handoff", payload)
			if err != nil {
				return err
			}
			if g.JSON && !res.IsError && len(res.Structured) > 0 {
				if res.Structured, err = stableHandoffJSON(res.Structured); err != nil {
					return err
				}
			}
			return printToolAnswer(cmd, g, res)
		},
	}
	cmd.Flags().StringVar(&base, "base", "", "Base revision to diff against (default: the revision the index was built at, else HEAD)")
	cmd.Flags().IntVar(&budget, "budget", mcp.HandoffDefaultBudget, "Estimated token budget for the text (bytes/4), 100 to 20000")
	cmd.Flags().StringVar(&goal, "goal", "", "Optional goal description for the handoff header")
	cmd.Flags().StringVar(&fromPR, "from-pr", "", "Render a task brief from a pull request number or 'diff' (the working tree)")
	cmd.Flags().StringVar(&client, "client", "", "Brief format with --from-pr: claude-code (default), cursor or codex")
	return cmd
}

// handoffCommandGitBudget bounds the command's git reads. The tool's own 5 s
// suits an agent waiting on a server; on a busy machine git ran past it and
// the command printed a capsule with nothing diffed. With oneShotDiskBudget it
// stays under the 60 s a tool call may take.
const handoffCommandGitBudget = 30 * time.Second

// stableHandoffJSON drops provenance.age_seconds, the one field that changes
// with the clock alone, so `handoff --json` is the same bytes for the same
// tree and index, as its help promises. provenance.last_resolve_at keeps
// when the index was built.
func stableHandoffJSON(raw json.RawMessage) (json.RawMessage, error) {
	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // numbers pass through as written, not via float64
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("handoff: decode the answer: %w", err)
	}
	if p, ok := doc["provenance"].(map[string]any); ok {
		delete(p, "age_seconds")
	}
	return json.Marshal(doc)
}
