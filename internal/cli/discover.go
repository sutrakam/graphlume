package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/discover"
	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/hookrouter"
)

// claudeConfigDir is where Claude Code keeps its settings and transcripts.
func claudeConfigDir(home string) string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d
	}
	return filepath.Join(home, ".claude")
}

func newDiscoverCmd(g *Global) *cobra.Command {
	var since, repo string
	cmd := &cobra.Command{
		Use:   "discover",
		Short: "Find what the Claude Code hook shortened, and what it could have",
		Long: `Reads Claude Code's transcripts of this project (~/.claude/projects) on this
machine and reports, in four parts:

  Already optimized   calls the hook wrapped or answered, matched to
                      .graphlume/hooks.db by session and hash
  Missed compression  noisy commands that ran unwrapped, and what to add to
                      .graphlume/pipeline.toml
  Missed navigation   whole-file Reads of long indexed files, and one indexed
                      name searched for again and again
  Where text came from  every result by how it was asked for, and how much of
                      it the same agent had already been shown

A missed saving is an estimate: the hook's own code, run on the result the
transcript holds. Commands are named by program and subcommand only. Nothing is
stored or sent.

  graphlume discover
  graphlume discover --since 30d --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root := g.Config().RepoRoot
			if cmd.Flags().Changed("repo") {
				abs, err := filepath.Abs(repo)
				if err != nil {
					return err
				}
				if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
					return fmt.Errorf("%w: --repo %q is not a directory", errInvalidArgument, repo)
				}
				root = abs
			}
			from, err := parseStatsTime("--since", since, time.Now().UTC())
			if err != nil {
				return err
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			o := discover.Options{Root: root, Since: from, Dirs: discover.Dirs(claudeConfigDir(home), root), HookRegistered: hookRegistered(home, root)}
			if o.Config, err = hookrouter.LoadConfig(root); err != nil {
				g.Log().Warn("pipeline.toml could not be read; its defaults are used", "error", err)
			}
			if l, err := hookledger.OpenReadOnly(ctx, root); err == nil {
				o.Ledger, err = l.Since(ctx, from)
				_ = l.Close()
				if err != nil {
					return err
				}
			} else if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if ix, stop := openHookIndex(ctx, root); ix != nil {
				defer stop()
				o.Index = ix
			}
			stopBusy := busy(cmd.OutOrStdout(), g, "Reading Claude Code transcripts")
			rep, err := discover.Scan(ctx, o)
			stopBusy()
			if err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), rep)
			}
			return renderDiscover(cmd.OutOrStdout(), rep, len(o.Dirs) > 0)
		},
	}
	cmd.Flags().StringVar(&since, "since", "7d", "read calls at or after this date, RFC 3339 time or duration back (7d, 24h)")
	cmd.Flags().StringVar(&repo, "repo", ".", "the project whose transcripts are read")
	return cmd
}

// renderSources prints where the text came from. Most of it can come by ways
// the hook leaves alone, and the parts above say nothing of those.
func renderSources(out io.Writer, rep *discover.Report) error {
	var total int64
	for _, s := range rep.Sources {
		total += s.Tokens
	}
	if total == 0 {
		return nil
	}
	_, _ = fmt.Fprintf(out, "\n4. Where the Text Came From\n")
	tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "   SOURCE\tCALLS\tTOKENS\tSHARE")
	for _, s := range rep.Sources {
		_, _ = fmt.Fprintf(tw, "   %s\t%s\t%s\t%d%%\n", s.Kind, humanCount(s.Calls), humanCount(s.Tokens), (100*s.Tokens+total/2)/total)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "   %s tokens (%d%%) were text the same agent had already been shown.\n"+
		"   The hook shortens single commands and Reads; chains, pipes and scripts run as written.\n",
		humanCount(rep.Repeated), (100*rep.Repeated+total/2)/total)
	return err
}

func renderDiscover(out io.Writer, rep *discover.Report, found bool) error {
	_, _ = fmt.Fprintf(out, "GraphLume discover: %s\n", rep.Repo)
	if !found {
		_, _ = fmt.Fprintln(out, "No Claude Code transcripts for this project on this machine.")
		return nil
	}
	_, _ = fmt.Fprintf(out, "%s tool calls (Bash, Read, Grep) in %d transcripts since %s\n", humanCount(rep.Calls), rep.Files, rep.Since)
	if rep.SkippedLines > 0 {
		_, _ = fmt.Fprintf(out, "%s lines could not be read and were skipped\n", humanCount(rep.SkippedLines))
	}

	a := rep.Already
	_, _ = fmt.Fprintf(out, "\n1. Already Optimized via GraphLume Hooks\n")
	switch {
	case a.Commands+a.Reads+a.Greps > 0:
		_, _ = fmt.Fprintf(out, "   %s verified: %s commands, %s reads, %s greps; %s tokens saved\n",
			humanCount(a.Commands+a.Reads+a.Greps), humanCount(a.Commands), humanCount(a.Reads), humanCount(a.Greps), humanCount(a.Saved))
	case rep.HookRegistered:
		_, _ = fmt.Fprintln(out, "   none yet: the hook is registered; restart Claude Code in this project if it has not been since")
	default:
		_, _ = fmt.Fprintln(out, "   none (register the hook with: graphlume init --claude)")
	}

	_, _ = fmt.Fprintf(out, "\n2. Missed Shell Compression Opportunities\n")
	if len(rep.Shell) == 0 {
		_, _ = fmt.Fprintln(out, "   none")
	} else {
		tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "   COMMAND\tCALLS\tTOKENS\tEST. SAVED\tDO")
		for _, f := range rep.Shell {
			_, _ = fmt.Fprintf(tw, "   %s\t%d\t%s\t%s\t%s\n", f.Command, f.Calls, humanCount(f.Tokens), humanCount(f.Saving), f.Suggestion)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}

	_, _ = fmt.Fprintf(out, "\n3. Missed AST Navigation Opportunities\n")
	switch {
	case !rep.Indexed:
		_, _ = fmt.Fprintln(out, "   not checked: no index (run graphlume init --index)")
	case len(rep.Navigation) == 0:
		_, _ = fmt.Fprintln(out, "   none")
	default:
		tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "   WHAT\tTARGET\tCALLS\tTOKENS\tEST. SAVED")
		for _, n := range rep.Navigation {
			what := "whole-file read"
			if n.Kind == "grep" {
				what = "repeated grep"
			}
			_, _ = fmt.Fprintf(tw, "   %s\t%s\t%d\t%s\t%s\n", what, n.Target, n.Calls, humanCount(n.Tokens), humanCount(n.Saving))
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if err := renderSources(out, rep); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "\nEstimated tokens missed: %s (%s)\n", humanCount(rep.Missed), rep.Basis)
	return err
}
