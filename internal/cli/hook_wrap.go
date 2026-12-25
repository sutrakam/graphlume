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

	"github.com/sutrakam/graphlume/internal/hookindex"
	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/hookrouter"
	"github.com/sutrakam/graphlume/internal/tee"
)

// hookSessionEnv is the session Claude Code runs a command for.
const hookSessionEnv = "CLAUDE_CODE_SESSION_ID"

// newExecCmd is 'hook wrap' under a name a person or an agent without the hook
// would type.
func newExecCmd(g *Global) *cobra.Command {
	cmd := newHookWrapCmd(g)
	cmd.Use = "exec [flags] -- <command> [args...]"
	cmd.Long = strings.ReplaceAll(cmd.Long, "graphlume hook wrap", "graphlume exec") +
		"\n\nThe same as 'graphlume hook wrap', which Claude Code's hook puts before a noisy\ncommand by itself."
	// As for the hook group: it runs anywhere, and as root it keeps nothing.
	cmd.PersistentPreRunE = hookRootGuard(g)
	return cmd
}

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

When the command fails, or a part of its output is not shown, everything it
printed is saved under .graphlume/tee, credentials redacted as it is written,
and the last line names the file, so the command need not be run again to see
the rest. After a failure the code of the first failing definitions follows.
Outside a project nothing can be saved, and the output is shown whole.
--keep-raw also keeps an unredacted copy, of a failure or with --always-tee,
under .graphlume/tee/raw for a person; the output printed never names it, and
the hook denies an agent's Read of it. Logs are kept for 7 days, 50 and 512 MB
at most. The exit code is the command's own.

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
	cmd.Flags().BoolVar(&alwaysTee, "always-tee", false, "save the whole output even when the command succeeds and all of it is shown")
	cmd.Flags().BoolVar(&keepRaw, "keep-raw", false, "also keep an unredacted copy of the log of a failure, or of one --always-tee saved, under .graphlume/tee/raw")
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
	shell := hookShell()
	if shell == "" && line != hookrouter.Join(args) {
		// Without a shell only plain words can be run; a line needs one.
		return &ExitCodeError{Code: 127, Err: fmt.Errorf("no POSIX shell found to run %q; set %s to Git's bash.exe", line, gitBashPathEnv)}
	}
	res, err := tee.Run(cmd.Context(), tee.Options{
		Root: keep, Cwd: cwd, Shell: shell, Command: line, Args: args, Stdin: os.Stdin,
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

// spoolRecord is how long a run that is over waits to be counted. The row is
// one line added to a file; the wait is for another process that is emptying it.
const spoolRecord = 2 * time.Second

// recordWrap adds the run to the ledger of a project that has a .graphlume
// directory; a run never creates one to keep a count in. The row goes to the
// ledger's spool and not to its database, which a busy machine may take longer
// to open than a command should be held up for.
func recordWrap(root, line string, res tee.Result, shown int64) {
	if fi, err := os.Stat(filepath.Join(root, IndexDir)); root == "" || err != nil || !fi.IsDir() {
		return
	}
	now := time.Now()
	hookledger.SpoolWithin(root, hookledger.Row{Session: os.Getenv(hookSessionEnv), Time: now, Tool: "Bash", Hash: hookledger.Hash(line),
		Route: hookledger.RouteWrap, Raw: res.RawBytes, Compressed: shown, ExitCode: &res.ExitCode, TeePath: res.Log}, spoolRecord)
	if !hookledger.SpoolFilling(root) {
		return
	}
	// Nobody has read the ledger for long: empty the spool while there is room.
	ctx, cancel := context.WithTimeout(context.Background(), hookRecord)
	defer cancel()
	if l, err := hookledger.Open(ctx, root); err == nil {
		_ = l.Prune(ctx, now)
		_ = l.Close()
	}
}

// gitBashPathEnv names Git's bash.exe on Windows, where Claude Code is told
// which bash to run its commands with.
const gitBashPathEnv = "CLAUDE_CODE_GIT_BASH_PATH"

// hookShell is the shell a command is run by: sh, which reads no startup file
// when it is given a command. The user's own shell would (zsh reads .zshenv),
// and a PATH set there again could run another program than the one the
// command would have run without the wrapper. On Windows it is "" when no
// bash-compatible sh is found: the command then runs without a shell.
func hookShell() string {
	return selectHookShell(runtime.GOOS, os.Getenv, func(p string) bool {
		fi, err := os.Stat(p) //nolint:gosec // G703: a candidate shell path; only stat'ed to see that it exists
		return err == nil && !fi.IsDir()
	}, exec.LookPath)
}

// selectHookShell picks the shell for goos. On Windows only a bash-compatible
// sh is taken, never cmd: the command was written for bash. It is the bash
// named by gitBashPathEnv, else the sh in Git's usr/bin, else "". Another sh
// on PATH is not trusted to be one.
func selectHookShell(goos string, getenv func(string) string, isFile func(string) bool, lookPath func(string) (string, error)) string {
	if goos != "windows" {
		const sh = "/bin/sh"
		if isFile(sh) {
			return sh
		}
		if p, err := lookPath("sh"); err == nil {
			return p
		}
		return sh
	}
	if p := getenv(gitBashPathEnv); p != "" && isFile(p) {
		return p
	}
	git, err := lookPath("git")
	if err != nil {
		return ""
	}
	// git.exe is in <Git>\cmd, <Git>\bin or <Git>\mingw64\bin.
	dir := filepath.Dir(git)
	for range 3 {
		dir = filepath.Dir(dir)
		if sh := filepath.Join(dir, "usr", "bin", "sh.exe"); isFile(sh) {
			return sh
		}
	}
	return ""
}
