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
		Long: `Builds a factual handoff capsule from git diff and the GraphLume index:
modified symbols (aligned to built_at_sha), compiler-proven vs inferred callers,
and recommended verification tests.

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
	cmd.Flags().StringVar(&base, "base", "", "Base revision to diff against (defaults to built_at_sha if stale, else HEAD)")
	cmd.Flags().IntVar(&budget, "budget", 800, "Estimated token budget (bytes/4)")
	cmd.Flags().StringVar(&goal, "goal", "", "Optional goal description for the handoff header")
	return cmd
}
