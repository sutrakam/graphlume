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
// failure exits non-zero, so a script cannot mistake the refusal for an
// answer: in text mode its report goes to stderr, and under --json the failure
// is the error document, with the tool's own code. The exit class follows that
// code: invalid_argument is a usage mistake (2), any other refusal is 1.
func printToolAnswer(cmd *cobra.Command, g *Global, res mcp.CallResult) error {
	if res.IsError {
		tf := toolFailureOf(res.Text)
		e := newExit(tf.exitCode(), tf).withLegacy(1)
		if !g.JSON {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), strings.TrimRight(res.Text, "\n"))
			e = e.silent()
		}
		return e
	}
	out := cmd.OutOrStdout()
	var err error
	if g.JSON && len(res.Structured) > 0 {
		err = emitJSON(out, res.Structured)
	} else {
		_, err = fmt.Fprintln(out, strings.TrimRight(res.Text, "\n"))
	}
	return err
}

// toolFailure is a tool's refusal: its error_code and its message, with the
// hint that follows it.
type toolFailure struct {
	code, message string
}

func (e *toolFailure) Error() string { return e.message }

func (e *toolFailure) Unwrap() error { return errToolReportedFailure }

// exitCode is the exit class of the tool's error code, so the exit and the
// --json error code tell a script the same thing.
func (e *toolFailure) exitCode() int {
	if e.code == "invalid_argument" {
		return exitCodeUsage
	}
	return exitCodeVerdict
}

// toolFailureOf reads a tool's error report: an error_code line, the message
// on the next line, then an optional "hint:" line. A report in another shape
// is the message as a whole, with code "error".
func toolFailureOf(text string) *toolFailure {
	tf := &toolFailure{code: "error"}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for i, l := range lines {
		code, ok := strings.CutPrefix(l, "error_code: ")
		if !ok || i+1 >= len(lines) {
			continue
		}
		tf.code, tf.message = strings.TrimSpace(code), strings.TrimSpace(lines[i+1])
		if i+2 < len(lines) {
			if hint, ok := strings.CutPrefix(lines[i+2], "hint: "); ok {
				tf.message += "; " + strings.TrimSpace(hint)
			}
		}
		return tf
	}
	tf.message = strings.TrimSpace(text)
	return tf
}
