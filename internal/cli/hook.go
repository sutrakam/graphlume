package cli

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/hookindex"
	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/hookrouter"
)

const (
	// hookInputWait is how long the hook waits for Claude Code's input, which
	// is written before the hook starts.
	hookInputWait = 1500 * time.Millisecond
	// hookDecide bounds a decision; past it the call goes through.
	hookDecide = 1000 * time.Millisecond
	// hookRecord bounds the ledger write; past it the row is dropped.
	hookRecord = 250 * time.Millisecond
	// hookIndexBusy caps how long the hook's read-only index open waits on a
	// SQLite lock; failing open immediately beats waiting 10s for a writer.
	hookIndexBusy = 50 * time.Millisecond
	// hookWallLimit bounds the entire pre-tool invocation so even stalled disk
	// I/O or Close() cannot push the process past Claude Code's 5s timeout.
	hookWallLimit = 2500 * time.Millisecond
)

// hookTimes are the pre-tool hook's bounds: the input read, the whole call,
// the decision and the ledger write.
type hookTimes struct{ input, wall, decide, record time.Duration }

// hookTimesKey carries hookTimes in a context. Only tests set it: those about
// what the hook answers, not how fast, lift the bounds, since on a loaded
// machine under -race a decision can take longer than hookDecide, and the
// hook then rightly fails open. TestPreToolFailsOpenQuicklyUnderWriteLock
// runs with the real bounds.
type hookTimesKey struct{}

// preToolTimes are the bounds for a call made under ctx.
func preToolTimes(ctx context.Context) hookTimes {
	if t, ok := ctx.Value(hookTimesKey{}).(hookTimes); ok {
		return t
	}
	return hookTimes{input: hookInputWait, wall: hookWallLimit, decide: hookDecide, record: hookRecord}
}

// newHookCmd is the parent of what Claude Code runs. It is not `hooks`, which
// manages this repository's Git hooks.
func newHookCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hook",
		Short: "Answer Claude Code's PreToolUse and PostToolUse hooks (for Git hooks, see 'hooks')",
		Long: `Commands Claude Code runs, registered by 'graphlume init --claude'.

They read the project's .graphlume/pipeline.toml, make no network request and
need nothing but this binary.`,
		// In place of the root's, which reads the project's configuration and
		// opens the request ledger: this runs before every tool call. The root
		// guard still applies, but a hook must never fail the user's call, so
		// as root it does not refuse: it writes nothing (hookReadOnly).
		PersistentPreRunE: hookRootGuard(g),
	}
	cmd.AddCommand(newHookPreToolCmd(g), newHookPostToolCmd(g), newHookWrapCmd(g), newHookFreshnessCmd(g), newHookCallerCmd(g))
	return cmd
}

// hookRootGuard notes whether the command may write, and refuses nothing.
func hookRootGuard(g *Global) func(*cobra.Command, []string) error {
	return func(c *cobra.Command, _ []string) error {
		g.hookReadOnly = refuseRoot(effectiveUID(), os.Getenv("SUDO_USER"), g.AllowRoot, c.CommandPath()) != nil
		return nil
	}
}

func newHookPreToolCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "pre-tool",
		Short: "Decide one tool call: pass it through, wrap it, or answer it from the index",
		Long: `Reads a PreToolUse event as JSON on standard input.

  Bash  A noisy command (wrap_commands in .graphlume/pipeline.toml, and
        'git diff') is rewritten to run under 'graphlume hook wrap'. No
        permission is decided. A command is left alone when it is compound,
        interactive, in the background or machine-readable, and whenever the
        rewrite would change what your permission rules say about it. A grep
        or rg for one exact indexed identifier in the project runs as
        written, with its definitions and callers added as context.
  Read  A whole-file Read of a long indexed file runs narrowed to its first
        lines, with its outline and line numbers added, so a later Edit of
        the file is accepted. A Read of 8 KB or more that this conversation
        already made, of lines that have not changed, runs narrowed to its
        first line with a note saying so; made again, it goes through. Any
        other Read with offset or limit, and every Read of Markdown, JSON,
        YAML, a notebook, a PDF or a picture, goes through.
  Grep  A search of the whole project for one exact indexed identifier runs
        as asked, with its definitions and callers added as context.
  Write A whole-file Write of a file this session read only through a
        narrowed Read is denied once; asked again, it goes through.

It exits 0 and prints nothing to let a call through, which is also what it does
on any error. Each decision is recorded in .graphlume/hooks.db as a hash, a
label and byte counts.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out, done := preTool(cmd.Context(), g, cmd.InOrStdin())
			if len(out) > 0 {
				if _, err := cmd.OutOrStdout().Write(out); err != nil {
					return nil //nolint:nilerr // a hook that fails would show the user an error for a call that is fine
				}
			}
			done()
			return nil
		},
	}
}

// preTool is the hook's answer, empty for a passthrough, and what to do once
// it has been written.
func preTool(ctx context.Context, g *Global, stdin io.Reader) (answer []byte, done func()) {
	done = func() {}
	times := preToolTimes(ctx)
	deadline := time.Now().Add(times.wall)
	// A panic here must not fail the user's call.
	defer func() {
		if recover() != nil {
			answer, done = nil, func() {}
		}
	}()
	in, ok := readPreTool(stdin, times.input)
	if !ok || g.hookReadOnly {
		return nil, done
	}
	return preToolFromInput(ctx, g, in, deadline)
}

// preToolFromInput is preTool for an input already read; deadline bounds the
// whole call.
func preToolFromInput(ctx context.Context, g *Global, in hookrouter.Input, deadline time.Time) (answer []byte, done func()) {
	done = func() {}
	defer func() {
		if recover() != nil {
			answer, done = nil, func() {}
		}
	}()
	rem := time.Until(deadline)
	if rem <= 0 {
		return nil, done
	}
	times := preToolTimes(ctx)
	budget := min(times.decide, rem)
	decideCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	type decision struct {
		answer []byte
		root   string
		row    hookledger.Row
		record bool
	}
	ch := make(chan decision, 1)
	go func() {
		var d decision
		defer func() {
			if recover() != nil {
				d = decision{}
			}
			ch <- d
		}()
		d.answer, d.root, d.row, d.record = decidePreToolRecord(decideCtx, g, in, nil, "")
	}()

	var res decision
	select {
	case res = <-ch:
	case <-decideCtx.Done():
		return nil, done
	}
	if res.record {
		done = func() {
			wait := min(times.record, time.Until(deadline))
			if wait <= 0 {
				return
			}
			recDone := make(chan struct{})
			go func() {
				defer close(recDone)
				// Spooled, not written to hooks.db: this process is started
				// before every tool call, and opening and closing the ledger
				// cost more than the decision (hookledger/spool.go). The next
				// reader of the ledger moves the row in.
				hookledger.Spool(res.root, res.row)
			}()
			select {
			case <-recDone:
			case <-time.After(wait):
			}
		}
	}
	return res.answer, done
}

func readPreTool(r io.Reader, wait time.Duration) (hookrouter.Input, bool) {
	type result struct {
		in  hookrouter.Input
		err error
	}
	ch := make(chan result, 1)
	go func() {
		in, err := hookrouter.ClaudeCode.Decode(r)
		ch <- result{in, err}
	}()
	select {
	case res := <-ch:
		return res.in, res.err == nil
	case <-time.After(wait):
		return hookrouter.Input{}, false
	}
}

// hookRoot is the project a tool call is in: --project, or the nearest folder
// at or above cwd with a .graphlume directory. It is "" outside a project.
func hookRoot(g *Global, cwd string) string {
	if g.Project != "" {
		abs, err := filepath.Abs(g.Project)
		if err != nil {
			return ""
		}
		return abs
	}
	if cwd == "" {
		wd, err := os.Getwd()
		if err != nil {
			return ""
		}
		cwd = wd
	}
	for d := filepath.Clean(cwd); filepath.IsAbs(d); d = filepath.Dir(d) {
		// The home directory's .graphlume is the machine's state, not a
		// project's.
		if refuseBroadRoot(d) != nil {
			return ""
		}
		// Not a link: a checkout can hold one, and state is written there.
		if fi, err := os.Lstat(filepath.Join(d, IndexDir)); err == nil && fi.IsDir() {
			return d
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
	return ""
}

// hookBinary is how a rewritten command names this program: by name when the
// shell will find it, else by its path.
func hookBinary() string {
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	}
	return hookBinaryFrom(exec.LookPath, exe)
}

// hookBinaryFrom is hookBinary for a PATH lookup and this binary's path exe
// ("" when unknown). A path started through the gl link names graphlume.
func hookBinaryFrom(lookPath func(string) (string, error), exe string) string {
	if _, err := lookPath("graphlume"); err == nil || exe == "" {
		return "graphlume"
	}
	return hookrouter.Quote(canonicalExecutable(exe))
}

// openHookIndex opens the project's index for one question. It is nil when
// there is none or it cannot be read.
func openHookIndex(ctx context.Context, root string) (*hookindex.Index, func()) {
	path := projectIndexPath(root)
	if _, err := os.Stat(path); err != nil {
		return nil, nil
	}
	db, err := openReadOnlySingleWithBusy(ctx, path, hookIndexBusy)
	if err != nil {
		return nil, nil
	}
	ix, err := hookindex.New(ctx, db, root)
	if err != nil || ix == nil {
		_ = db.Close()
		return nil, nil
	}
	return ix, func() { _ = db.Close() }
}

// hookRules are the permission rules in force for a tool call made in cwd.
func hookRules(home, root, cwd string) hookrouter.Rules {
	return hookrouter.SystemRules(hookrouter.SettingsFiles(
		[]string{filepath.Join(home, ".claude"), os.Getenv("CLAUDE_CONFIG_DIR")},
		[]string{root, os.Getenv("CLAUDE_PROJECT_DIR"), cwd}))
}

// semanticDiffAvailable reports whether `graphlume diff` can answer for the
// working tree. It compares two indexed runs, so `git diff` is wrapped; a
// --semantic flag on it is what would change that.
func semanticDiffAvailable(g *Global) bool {
	return newDiffCmd(g).Flags().Lookup("semantic") != nil
}
