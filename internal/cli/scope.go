package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/mcp"

	"github.com/spf13/cobra"
)

func newScopeCmd(g *Global) *cobra.Command {
	var maxFiles int

	cmd := &cobra.Command{
		Use:   "scope <task>",
		Short: "Brief a task before coding: entry files, tests to run, files not to read",
		Long: `Reads the task the way 'graphlume context' does (the same parser and graph
walk) and lists:

  - the entry files, most relevant first;
  - the tests to run, found by the tests capability, strongest evidence first
    (a test reached by a proven call before one matched by its file name);
  - the files not to open in full (generated, vendored, lock or oversized),
    and the change hotspots among the entry files, in a stable block whose
    prefix_sha256 is the same on every run against the same index.

An empty test list is unresolved, not absent. --json prints the structured
answer.

  graphlume scope "add retry to the payment callback"
  graphlume scope --max-files 20 --json "rename the order status enum"`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			req := map[string]any{"task": args[0]}
			if maxFiles != 0 {
				req["max_files"] = maxFiles
			}
			payload, err := json.Marshal(req)
			if err != nil {
				return err
			}
			srv, closeServer, err := openAgentServer(ctx, g, agentServerOptions{Profile: config.MCPFull})
			if err != nil {
				return err
			}
			defer closeServer()
			inv, err := srv.NewInvoker(ctx, "cli")
			if err != nil {
				return err
			}
			defer func() { _ = inv.Close() }()

			res, err := inv.Call(ctx, "scope", payload)
			if err != nil {
				return err
			}
			return printToolAnswer(cmd, g, res)
		},
	}
	cmd.Flags().IntVar(&maxFiles, "max-files", 0, "Most entry files to list, 1 to 50 (default 10)")
	return cmd
}

// printToolAnswer prints a tool's answer for a command that is one tool:
// the structured answer under --json, else the text. A tool that reported a
// failure (a refused argument, no index) exits 1 after printing its own
// report, so a script cannot mistake the refusal for an answer.
func printToolAnswer(cmd *cobra.Command, g *Global, res mcp.CallResult) error {
	out := cmd.OutOrStdout()
	var err error
	if g.JSON && len(res.Structured) > 0 && !res.IsError {
		err = emitJSON(out, res.Structured)
	} else {
		_, err = fmt.Fprintln(out, strings.TrimRight(res.Text, "\n"))
	}
	if err != nil {
		return err
	}
	if res.IsError {
		return &ExitCodeError{Code: 1, Silent: true, Err: errToolReportedFailure}
	}
	return nil
}
