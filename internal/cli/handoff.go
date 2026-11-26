package cli

import (
	"encoding/json"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/config"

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
the index was built at (the default base). Against any other base the capsule
says line_mapping_unaligned and lists files only. An empty caller or test
section is unresolved, not absent. The text fits --budget (bytes/4); --json
carries the complete lists under "handoff".

  graphlume handoff
  graphlume handoff --budget 800 --goal "refactor auth middleware"
  graphlume handoff --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			args := map[string]any{}
			if base != "" {
				args["base"] = base
			}
			if budget > 0 {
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
			out := cmd.OutOrStdout()
			if g.JSON {
				return emitJSON(out, res.Structured)
			}
			_, err = fmt.Fprintln(out, res.Text)
			return err
		},
	}
	cmd.Flags().StringVar(&base, "base", "", "Base revision to diff against (default: the revision the index was built at, else HEAD)")
	cmd.Flags().IntVar(&budget, "budget", 800, "Estimated token budget for the text (bytes/4), 100 to 20000")
	cmd.Flags().StringVar(&goal, "goal", "", "Optional goal description for the handoff header")
	return cmd
}
