package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/cacheobs"
	"github.com/satyendrakumarsingh/graphlume/internal/claudeconfig"
)

// statuslineReadLimit is how long the status line waits for Claude Code's
// input, which is written before the command starts.
const statuslineReadLimit = 50 * time.Millisecond

// statuslineMargin is the spacing Claude Code adds around the line.
const statuslineMargin = 4

func newStatuslineCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "statusline",
		Short: "Show the session's prompt cache in Claude Code's status line",
		Long: `Prints one line for Claude Code's status line from the JSON Claude Code sends on
standard input: how long the prompt cache stays warm, its hit ratio, how full
the context is, and the 5-hour limit when there is one. For two minutes after a
cache miss it names the cause. When a 5-minute cache is about to go cold under
a context at least half full, it suggests a handoff.

  graphlume statusline install            set it up in ~/.claude/settings.json
  graphlume statusline install --scope local
  graphlume statusline remove

It reads standard input and writes standard output: no file, index, database or
network, and nothing is stored. It always exits 0, because Claude Code shows
nothing for a command that fails. The cache figures need Claude Code 2.1.251 or
later, miss causes 2.1.260. They cover the main conversation, not subagents.`,
		Args: cobra.NoArgs,
		// In place of the root's: that reads the project's configuration and
		// opens the request ledger, and this runs every few seconds. Cobra runs
		// only this pre-run for install and remove too, so it applies the root
		// guard (rootguard.go) to them: they write Claude Code's settings file
		// and a .graphlume.bak, which root would leave root-owned. The bare
		// status line writes nothing and stays exempt.
		PersistentPreRunE: func(c *cobra.Command, _ []string) error {
			if c.Name() == "statusline" {
				return nil
			}
			return refuseRoot(effectiveUID(), os.Getenv("SUDO_USER"), g.AllowRoot, c.CommandPath())
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			st := cacheobs.NoData()
			if s, ok := cacheobs.Read(cmd.InOrStdin(), statuslineReadLimit); ok {
				st = cacheobs.NewState(s, time.Now())
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), st)
			}
			width := 0
			if n, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && n > statuslineMargin {
				width = n - statuslineMargin
			}
			_, err := fmt.Fprintln(rawWriter(cmd.OutOrStdout()), cacheobs.Render(st, width, os.Getenv("NO_COLOR") == ""))
			return err
		},
	}
	cmd.AddCommand(newStatuslineInstallCmd(), newStatuslineRemoveCmd())
	return cmd
}

// statuslineSettings is the settings file a scope names.
func statuslineSettings(scope string) (string, error) {
	switch scope {
	case "user":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".claude", "settings.json"), nil
	case "local":
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		return filepath.Join(wd, ".claude", "settings.local.json"), nil
	}
	return "", fmt.Errorf("%w: --scope %q: want user or local", errInvalidArgument, scope)
}

const scopeHelp = "user (~/.claude/settings.json) or local (.claude/settings.local.json here: you only, this project)"

func newStatuslineInstallCmd() *cobra.Command {
	var scope string
	var replace bool
	cmd := &cobra.Command{
		Use:         "install",
		Annotations: map[string]string{textOnlyOutput: "true"},
		// statusline replaces the root's pre-run, so the check runs here.
		PreRunE: func(c *cobra.Command, _ []string) error { return checkJSONOutput(c, jsonFlag(c)) },
		Short:   "Make this Claude Code's status line",
		Long: `Adds statusLine to a Claude Code settings file and changes nothing else in it.
The previous file is kept beside it as <name>.graphlume.bak. A status line
GraphLume did not write is left alone unless --replace is given.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := statuslineSettings(scope)
			if err != nil {
				return err
			}
			changed, err := claudeconfig.Edit(path, func(b []byte) ([]byte, error) { return claudeconfig.Set(b, replace) })
			if errors.Is(err, claudeconfig.ErrOther) {
				return fmt.Errorf("%w; run 'graphlume statusline install --replace' to replace it", err)
			}
			return statuslineSaid(cmd.OutOrStdout(), err, changed, "Added the status line to "+path+". Restart Claude Code to see it.", "Already in "+path+".")
		},
	}
	cmd.Flags().StringVar(&scope, "scope", "user", scopeHelp)
	cmd.Flags().BoolVar(&replace, "replace", false, "replace a status line GraphLume did not write")
	return cmd
}

func newStatuslineRemoveCmd() *cobra.Command {
	var scope string
	cmd := &cobra.Command{
		Use:         "remove",
		Annotations: map[string]string{textOnlyOutput: "true"},
		// statusline replaces the root's pre-run, so the check runs here.
		PreRunE: func(c *cobra.Command, _ []string) error { return checkJSONOutput(c, jsonFlag(c)) },
		Short:   "Take GraphLume's status line out of Claude Code's settings",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := statuslineSettings(scope)
			if err != nil {
				return err
			}
			changed, err := claudeconfig.Edit(path, claudeconfig.Remove)
			return statuslineSaid(cmd.OutOrStdout(), err, changed, "Removed the status line from "+path+".", "GraphLume's status line is not in "+path+".")
		},
	}
	cmd.Flags().StringVar(&scope, "scope", "user", scopeHelp)
	return cmd
}

func statuslineSaid(out io.Writer, err error, changed bool, did, didNot string) error {
	if err != nil {
		return err
	}
	if !changed {
		did = didNot
	}
	_, err = fmt.Fprintln(out, did)
	return err
}

// jsonFlag reads the global --json flag from c's flags.
func jsonFlag(c *cobra.Command) bool {
	v, _ := c.Flags().GetBool("json")
	return v
}

// initStatusline is the status line step of init --all. It installs
// GraphLume's when Claude Code is on this machine and no settings file (user,
// project or project-local) sets one. A status line that is already there is
// never replaced: when it is not GraphLume's, the command that switches is
// printed. With localOnly the line goes into the project's own
// .claude/settings.local.json instead of the user's settings. The result is
// "installed", "present", "other" or "skipped" (Claude Code not found).
func initStatusline(home, root string, localOnly bool, out io.Writer) (string, error) {
	var claudeCode bool
	for _, c := range mcpClients(home, root) {
		if c.Name == "Claude Code" && clientInstalled(c) {
			claudeCode = true
		}
	}
	if !claudeCode {
		return "skipped", nil
	}
	for _, path := range claudeSettings(home, root) {
		data, err := claudeconfig.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		s, ok, err := claudeconfig.Read(data)
		if err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		switch {
		case !ok:
		case s.Ours():
			return "present", nil
		default:
			_, err := fmt.Fprintf(out, "Claude Code already has a status line (%s); left as it is. To use GraphLume's instead, run 'graphlume statusline install --replace'.\n", path)
			return "other", err
		}
	}
	path, scope := filepath.Join(home, ".claude", "settings.json"), ""
	if localOnly {
		path, scope = filepath.Join(root, ".claude", "settings.local.json"), " --scope local"
	}
	changed, err := claudeconfig.Edit(path, func(b []byte) ([]byte, error) { return claudeconfig.Set(b, false) })
	if err != nil {
		return "", err
	}
	if !changed {
		return "present", nil
	}
	_, err = fmt.Fprintf(out, "Added GraphLume's status line to Claude Code (%s). Restart Claude Code to see it; 'graphlume statusline remove%s' takes it out, --no-statusline skips it.\n", path, scope)
	return "installed", err
}
