package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/stacktrace"

	"github.com/spf13/cobra"
)

func newTraceLookupCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "trace-lookup [file]",
		Short: "Resolve a stack trace to the repository's files, definitions and tests",
		Long: `Reads a stack trace from a file, or from standard input when no file (or -) is
given, and ties each frame to the index: Go panics and goroutine dumps, Java and
Kotlin exceptions, Python tracebacks and V8 (Node.js, Chrome) stacks.

  graphlume trace-lookup < crash.txt
  graphlume trace-lookup panic.log
  pbpaste | graphlume trace-lookup --json

Container and CI prefixes (/app/, /go/src/<module>/, /home/runner/work/...) are
stripped by the longest path suffix shared with an indexed file; Java and Kotlin
frames resolve through package and class. Each frame is owned (with the
definition its line falls in, its declaration and the tests that reach it),
ambiguous (several indexed files match equally well: unresolved, candidates
listed), external (standard library or a dependency) or unmatched (no indexed
file; not proof it is third-party). The innermost owned frame of the root cause
is the primary suspect. --json carries every frame under "stack_trace".

The trace is read up to 256 KB; a longer one is refused. This is the stacktrace
agent tool.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			in := cmd.InOrStdin()
			if len(args) == 1 && args[0] != "-" {
				// A regular file only, opened without blocking: a FIFO
				// with no writer would otherwise hang the command.
				f, err := security.OpenRegular(args[0])
				if err != nil {
					return err
				}
				defer func() { _ = f.Close() }()
				in = f
			}
			// One byte over the cap is enough to know the input is too long,
			// without reading a whole log into memory.
			raw, err := io.ReadAll(io.LimitReader(in, stacktrace.MaxInputBytes+1))
			if err != nil {
				return err
			}
			if len(raw) > stacktrace.MaxInputBytes {
				return exitUsage(fmt.Errorf("%w: pass the trace from its first exception line, without the rest of the log", stacktrace.ErrTooLarge))
			}
			if strings.TrimSpace(string(raw)) == "" {
				return exitUsage(errors.New("no stack trace given: pass a file, or pipe the trace to standard input"))
			}
			payload, err := json.Marshal(map[string]any{"trace": string(raw)})
			if err != nil {
				return err
			}
			srv, closeServer, err := openAgentServer(ctx, g, agentServerOptions{Profile: config.MCPFull, OneShot: true})
			if err != nil {
				return err
			}
			defer closeServer()
			inv, err := srv.NewInvoker(ctx, "cli")
			if err != nil {
				return err
			}
			defer func() { _ = inv.Close() }()
			res, err := inv.Call(ctx, "stacktrace", payload)
			if err != nil {
				return err
			}
			return printToolAnswer(cmd, g, res)
		},
	}
}
