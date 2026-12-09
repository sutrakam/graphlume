package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/hookindex"
	"github.com/satyendrakumarsingh/graphlume/internal/hookledger"
	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
	"github.com/satyendrakumarsingh/graphlume/internal/tee"
)

// hookSessionEnv is the session Claude Code runs a command for.
const hookSessionEnv = "CLAUDE_CODE_SESSION_ID"

func newHookWrapCmd(g *Global) *cobra.Command {
	var alwaysTee, keepRaw bool
	var maxTokens int
	cmd := &cobra.Command{
		Use:         "wrap [flags] -- <command> [args...]",
		Annotations: map[string]string{textOnlyOutput: "true"},
		Short:       "Run a command, print its output shortened, and exit with its code",
		Long: `Runs a command and prints a shortened form of its output: no colour, progress or
passing tests, diagnostics gathered by file with the definition each is in,
repeated lines folded, credentials hidden, and the rest held to
max_output_tokens (.graphlume/pipeline.toml) with the beginning, the errors and
the end kept.

When the command fails, everything it printed is saved under .graphlume/tee,
credentials redacted as it is written, and the code of the first failing
definitions follows. --keep-raw also keeps an unredacted copy under
.graphlume/tee/raw for a person; the output printed never names it, and the
hook denies an agent's Read of it. Logs are kept for 7 days, 50 at most. The
exit code is the command's own.

  graphlume hook wrap -- go test ./...
  graphlume hook wrap --always-tee -- make check
  graphlume hook wrap -- 'go test ./... | tee out.txt'`,
		Args: cobra.MinimumNArgs(1),
		// The hook group skips the root's pre-run; refuse --json and a
		// negative --max-tokens here.
		PreRunE: func(c *cobra.Command, _ []string) error {
			if err := checkIntFlags(c); err != nil {
				return err
			}
			return checkJSONOutput(c, jsonFlag(c))
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return runHookWrap(cmd, g, args, alwaysTee, keepRaw, maxTokens)
		},
	}
	cmd.Flags().BoolVar(&alwaysTee, "always-tee", false, "save the whole output even when the command succeeds")
	cmd.Flags().BoolVar(&keepRaw, "keep-raw", false, "also keep an unredacted copy of a saved log under .graphlume/tee/raw")
	cmd.Flags().IntVar(&maxTokens, "max-tokens", 0, "most of the output to print, in tokens of 4 bytes (default: max_output_tokens)")
	// Everything from the command on is the command's, with or without --.
	cmd.Flags().SetInterspersed(false)
	return cmd
}

func runHookWrap(cmd *cobra.Command, g *Global, args []string, alwaysTee, keepRaw bool, maxTokens int) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	// One argument that is more than a word is a command line a person quoted.
	line := hookrouter.Join(args)
	if len(args) == 1 && strings.ContainsAny(args[0], " \t\n|&;<>()$`") {
		line, args = args[0], strings.Fields(args[0])
	}
	root := hookRoot(g, cwd)
	cfg := hookrouter.DefaultConfig()
	if root != "" {
		if c, err := hookrouter.LoadConfig(root); err == nil {
			cfg = c
		}
	}
	if maxTokens > 0 {
		cfg.MaxOutputTokens = maxTokens
	}
	// As root nothing is kept: a log under .graphlume/tee would be
	// root-owned. The command still runs and its output is still shortened.
	keep := root
	if g.hookReadOnly {
		keep = ""
	}
	var closeIndex func()
	defer func() {
		if closeIndex != nil {
			closeIndex()
		}
	}()
	res, err := tee.Run(cmd.Context(), tee.Options{
		Root: keep, Cwd: cwd, Shell: hookShell(), Command: line, Args: args, Stdin: os.Stdin,
		MaxTokens: cfg.MaxOutputTokens, AlwaysTee: alwaysTee, KeepRaw: keepRaw,
		Index: func() *hookindex.Index {
			if keep == "" {
				return nil
			}
			ixCtx, cancel := context.WithTimeout(context.Background(), hookDecide)
			defer cancel()
			ix, stop := openHookIndex(ixCtx, root)
			closeIndex = stop
			return ix
		},
	})
	if err != nil {
		return &ExitCodeError{Code: res.ExitCode, Err: err}
	}
	shown := res.Shown
	if res.Log != "" && !sameDir(root, cwd) {
		// Relative to the project it would name another file from here.
		shown = strings.TrimSuffix(shown, res.Log) + filepath.Join(root, filepath.FromSlash(res.Log))
	}
	if shown != "" {
		shown += "\n"
		// The wrapped command's own output, for the agent: passed as it is.
		_, _ = fmt.Fprint(rawWriter(cmd.OutOrStdout()), shown)
	}
	recordWrap(keep, line, res, int64(len(shown)))
	if res.ExitCode != 0 {
		return &ExitCodeError{Code: res.ExitCode, Silent: true}
	}
	return nil
}

// sameDir reports two paths to one directory, links followed.
func sameDir(a, b string) bool {
	x, errA := os.Stat(a)
	y, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(x, y)
}

// recordWrap adds the run to the ledger of a project that has a .graphlume
// directory; a run never creates one to keep a count in.
func recordWrap(root, line string, res tee.Result, shown int64) {
	if fi, err := os.Stat(filepath.Join(root, IndexDir)); root == "" || err != nil || !fi.IsDir() {
		return
	}
	recDone := make(chan struct{})
	go func() {
		defer close(recDone)
		ctx, cancel := context.WithTimeout(context.Background(), hookRecord)
		defer cancel()
		now := time.Now()
		l, err := hookledger.Open(ctx, root)
		if err != nil {
			return
		}
		defer func() { _ = l.Close() }()
		_ = l.Add(ctx, hookledger.Row{Session: os.Getenv(hookSessionEnv), Time: now, Tool: "Bash", Hash: hookledger.Hash(line),
			Route: hookledger.RouteWrap, Raw: res.RawBytes, Compressed: shown, ExitCode: &res.ExitCode, TeePath: res.Log})
		_ = l.Prune(ctx, now)
	}()
	select {
	case <-recDone:
	case <-time.After(hookRecord):
	}
}

// hookShell is the shell a command is run by: sh, which reads no startup file
// when it is given a command. The user's own shell would (zsh reads .zshenv),
// and a PATH set there again could run another program than the one the
// command would have run without the wrapper.
func hookShell() string {
	const sh = "/bin/sh"
	if _, err := os.Stat(sh); err == nil && runtime.GOOS != "windows" {
		return sh
	}
	if p, err := exec.LookPath("sh"); err == nil {
		return p
	}
	if runtime.GOOS == "windows" {
		return "cmd"
	}
	return sh
}
