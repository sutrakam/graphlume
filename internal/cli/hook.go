package cli

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/hookindex"
	"github.com/satyendrakumarsingh/graphlume/internal/hookledger"
	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
)

const (
	// hookInputWait is how long the hook waits for Claude Code's input, which
	// is written before the hook starts.
	hookInputWait = 2 * time.Second
	// hookDecide bounds a decision; past it the call goes through.
	hookDecide = 500 * time.Millisecond
	// hookRecord bounds the ledger write; past it the row is dropped.
	hookRecord = 250 * time.Millisecond
)

// newHookCmd is the parent of what Claude Code runs. It is not `hooks`, which
// manages this repository's Git hooks.
func newHookCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hook",
		Short: "Answer Claude Code's PreToolUse hook (for Git hooks, see 'hooks')",
		Long: `Commands Claude Code runs, registered by 'graphlume init --claude'.

They read the project's .graphlume/pipeline.toml, make no network request and
need nothing but this binary.`,
		// In place of the root's, which reads the project's configuration and
		// opens the request ledger: this runs before every tool call.
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
	}
	cmd.AddCommand(newHookPreToolCmd(g), newHookWrapCmd(g))
	return cmd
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
        rewrite would change what your permission rules say about it.
  Read  A whole-file Read of a long indexed file is answered with its outline
        and line numbers. A Read with offset or limit always goes through.
  Grep  A search of the whole project for one exact indexed identifier is
        answered with its definitions and callers.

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
	// A panic here must not fail the user's call.
	defer func() {
		if recover() != nil {
			answer, done = nil, func() {}
		}
	}()
	in, ok := readPreTool(stdin)
	if !ok {
		return nil, done
	}
	root := hookRoot(g, in.CWD)
	if root == "" {
		return nil, done
	}
	cfg, err := hookrouter.LoadConfig(root)
	if err != nil {
		return nil, done // doctor says why
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, done
	}
	ctx, cancel := context.WithTimeout(ctx, hookDecide)
	defer cancel()
	var closeIndex func()
	defer func() {
		if closeIndex != nil {
			closeIndex()
		}
	}()
	r := hookrouter.Router{
		Root: root, Config: cfg, Binary: hookBinary(),
		Rules: func() hookrouter.Rules { return hookRules(home, root, in.CWD) },
		Index: func(ctx context.Context) hookrouter.Index {
			ix, stop := openHookIndex(ctx, root)
			closeIndex = stop
			if ix == nil {
				return nil // not ix: a nil *Index in the interface is not nil
			}
			return ix
		},
		SemanticDiff: semanticDiffAvailable(g),
	}
	out, row, record := r.Dispatch(ctx, in)
	if out != nil {
		if answer, err = out.Encode(); err != nil {
			return nil, done
		}
	}
	if record {
		done = func() {
			ctx, cancel := context.WithTimeout(context.Background(), hookRecord)
			defer cancel()
			hookledger.Record(ctx, root, row)
		}
	}
	return answer, done
}

func readPreTool(r io.Reader) (hookrouter.Input, bool) {
	type result struct {
		in  hookrouter.Input
		err error
	}
	ch := make(chan result, 1)
	go func() {
		in, err := hookrouter.ReadInput(r)
		ch <- result{in, err}
	}()
	select {
	case res := <-ch:
		return res.in, res.err == nil
	case <-time.After(hookInputWait):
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
	if _, err := exec.LookPath("graphlume"); err == nil {
		return "graphlume"
	}
	if exe, err := os.Executable(); err == nil {
		return hookrouter.Quote(exe)
	}
	return "graphlume"
}

// openHookIndex opens the project's index for one question. It is nil when
// there is none or it cannot be read.
func openHookIndex(ctx context.Context, root string) (*hookindex.Index, func()) {
	path := projectIndexPath(root)
	if _, err := os.Stat(path); err != nil {
		return nil, nil
	}
	db, err := openReadOnlySingle(ctx, path)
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
