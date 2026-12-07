package cli

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/mcp"

	"github.com/spf13/cobra"
)

func newHandoffCmd(g *Global) *cobra.Command {
	var (
		base   string
		budget int
		goal   string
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
  graphlume handoff --json`,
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
			payload, err := json.Marshal(args)
			if err != nil {
				return err
			}
			srv, closeServer, err := openAgentServer(ctx, g, agentServerOptions{
				Profile: config.MCPFull,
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
	return cmd
}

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
